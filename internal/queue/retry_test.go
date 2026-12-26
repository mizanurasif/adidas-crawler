package queue

import (
	"errors"
	"testing"
	"time"
)

var errTimeout = errors.New("timeout")

// retryNow ends every retry delay.
func retryNow(t *testing.T, q *Queue) {
	t.Helper()
	if _, err := q.pool.Exec(ctx, "UPDATE urls SET next_attempt_at = now()"); err != nil {
		t.Fatal(err)
	}
}

func checkURL(t *testing.T, q *Queue, id int64, wantStatus, wantError string) {
	t.Helper()
	var status, lastError string
	if err := q.pool.QueryRow(ctx, "SELECT status, coalesce(last_error, '') FROM urls WHERE id = $1", id).
		Scan(&status, &lastError); err != nil {
		t.Fatal(err)
	}
	if status != wantStatus || lastError != wantError {
		t.Errorf("got %s %q, want %s %q", status, lastError, wantStatus, wantError)
	}
}

func TestRetryDelayDoubles(t *testing.T) {
	for i, want := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute} {
		for range 100 {
			got := retryDelay(i + 1)
			if got < want*8/10 || got > want*12/10 {
				t.Fatalf("attempt %d: got %s, want about %s", i+1, got, want)
			}
		}
	}
}

func TestRetryWaitsThenFailsAfterFiveAttempts(t *testing.T) {
	q := newQueue(t)
	add(t, q, product("A"))
	var j Job
	for attempt := 1; attempt <= 5; attempt++ {
		j = claim(t, q)
		if j.Attempts != attempt {
			t.Fatalf("got attempt %d, want %d", j.Attempts, attempt)
		}
		if err := q.Retry(ctx, j, errTimeout); err != nil {
			t.Fatal(err)
		}
		if _, err := q.Claim(ctx); !errors.Is(err, ErrNoJob) {
			t.Fatalf("URL was offered again without a delay: %v", err)
		}
		retryNow(t, q)
	}
	checkURL(t, q, j.ID, "failed", "timeout")

	if n, err := q.RetryFailed(ctx); n != 1 || err != nil {
		t.Fatalf("RetryFailed: got %d %v, want 1", n, err)
	}
	if j := claim(t, q); j.Attempts != 1 {
		t.Errorf("got attempt %d after RetryFailed, want 1", j.Attempts)
	}
}

func TestReleaseDoesNotCountTheAttempt(t *testing.T) {
	q := newQueue(t)
	add(t, q, product("A"))
	for range 10 {
		j := claim(t, q)
		if j.Attempts != 1 {
			t.Fatalf("got attempt %d, want 1", j.Attempts)
		}
		if err := q.Release(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
}

func TestURLThatKeepsCrashingWorkersIsGivenUp(t *testing.T) {
	q := newQueue(t)
	add(t, q, product("A"))
	id := int64(0)
	for range 5 {
		id = claim(t, q).ID
		expireLeases(t, q)
	}
	if _, err := q.Claim(ctx); !errors.Is(err, ErrNoJob) {
		t.Fatalf("URL was offered a sixth time: %v", err)
	}
	checkURL(t, q, id, "failed", "the worker stopped during the last attempt")
}

func TestLateWorkerCannotChangeTheURL(t *testing.T) {
	q := newQueue(t)
	add(t, q, product("A"))
	late := claim(t, q)
	expireLeases(t, q)
	current := claim(t, q)
	for name, err := range map[string]error{
		"Retry":   q.Retry(ctx, late, errTimeout),
		"Release": q.Release(ctx, late),
		"Fail":    q.Fail(ctx, late, errTimeout),
		"Skip":    q.Skip(ctx, late, "404"),
	} {
		if !errors.Is(err, ErrLeaseLost) {
			t.Errorf("%s: got %v, want ErrLeaseLost", name, err)
		}
	}
	checkURL(t, q, current.ID, "working", "")
}
