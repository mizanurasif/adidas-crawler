package queue

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

// newSite returns a queue with one product on "shop" and a short interval.
func newSite(t *testing.T, interval time.Duration) *Queue {
	t.Helper()
	q := newQueue(t)
	add(t, q, product("A"))
	setSite(t, q, "request_interval = $1::interval", interval)
	return q
}

func setSite(t *testing.T, q *Queue, set string, args ...any) {
	t.Helper()
	if _, err := q.pool.Exec(ctx, "UPDATE sites SET "+set, args...); err != nil {
		t.Fatal(err)
	}
}

// endPause makes the current pause look finished.
func endPause(t *testing.T, q *Queue) {
	t.Helper()
	setSite(t, q, "paused_until = now()")
}

func want(t *testing.T, what string, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func TestWorkersShareOneRateLimit(t *testing.T) {
	const interval = 100 * time.Millisecond
	q := newSite(t, interval)
	var mu sync.Mutex
	var sent []time.Time
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if err := q.Wait(ctx, "shop"); err != nil {
				t.Error(err)
			}
			mu.Lock()
			sent = append(sent, time.Now())
			mu.Unlock()
		})
	}
	wg.Wait()
	slices.SortFunc(sent, time.Time.Compare)
	// 10 requests have 9 gaps. Allow one interval for timing noise.
	if total := sent[9].Sub(sent[0]); total < 8*interval {
		t.Errorf("10 requests took %s, want about %s", total, 9*interval)
	}
}

func TestTooManyRequestsPausesAndHalvesSpeedOnce(t *testing.T) {
	q := newSite(t, 2*time.Second)
	for range 3 { // three workers report the same 429
		want(t, "TooManyRequests", q.TooManyRequests(ctx, "shop", time.Minute), nil)
	}
	want(t, "Wait", q.Wait(ctx, "shop"), ErrPaused)
	_, err := q.Claim(ctx)
	want(t, "Claim on a paused site", err, ErrNoJob)

	var interval time.Duration
	if err := q.pool.QueryRow(ctx, "SELECT request_interval FROM sites").Scan(&interval); err != nil {
		t.Fatal(err)
	}
	if interval != 4*time.Second {
		t.Errorf("got interval %s, want 4s", interval)
	}
	endPause(t, q)
	claim(t, q)
	want(t, "Wait after the pause", q.Wait(ctx, "shop"), nil)
}

func TestPauseStopsWorkersAlreadyWaiting(t *testing.T) {
	q := newSite(t, 500*time.Millisecond)
	want(t, "first Wait", q.Wait(ctx, "shop"), nil)
	result := make(chan error)
	go func() { result <- q.Wait(ctx, "shop") }()
	time.Sleep(100 * time.Millisecond)
	want(t, "Blocked", q.Blocked(ctx, "shop"), nil)
	want(t, "waiting worker", <-result, ErrPaused)
}

func TestSiteReopensIfTestRequestSucceeds(t *testing.T) {
	q := newSite(t, time.Millisecond)
	want(t, "Blocked", q.Blocked(ctx, "shop"), nil)
	want(t, "late 403", q.Blocked(ctx, "shop"), nil)
	want(t, "late success", q.Succeeded(ctx, "shop"), nil)
	want(t, "Wait during the pause", q.Wait(ctx, "shop"), ErrPaused)

	endPause(t, q)
	want(t, "test request", q.Wait(ctx, "shop"), nil)
	want(t, "second worker during the test", q.Wait(ctx, "shop"), ErrPaused)
	want(t, "Succeeded", q.Succeeded(ctx, "shop"), nil)
	want(t, "Wait once reopened", q.Wait(ctx, "shop"), nil)
	want(t, "another Wait once reopened", q.Wait(ctx, "shop"), nil)
}

func TestSecondBlockStopsTheSite(t *testing.T) {
	q := newSite(t, time.Millisecond)
	want(t, "first Blocked", q.Blocked(ctx, "shop"), nil)
	endPause(t, q)
	want(t, "test request", q.Wait(ctx, "shop"), nil)
	want(t, "second Blocked", q.Blocked(ctx, "shop"), ErrBlocked)
	want(t, "Wait", q.Wait(ctx, "shop"), ErrBlocked)
	_, err := q.Claim(ctx)
	want(t, "Claim", err, ErrNoJob)

	want(t, "Unblock", q.Unblock(ctx, "shop"), nil)
	want(t, "Wait after Unblock", q.Wait(ctx, "shop"), nil)
}
