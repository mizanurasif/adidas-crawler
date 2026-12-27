package queue

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	blockPause       = 15 * time.Minute // after a 403
	defaultPause     = 5 * time.Minute  // after a 429 that doesn't say how long
	slowestInterval  = time.Minute      // repeated 429s never slow us beyond this
	maxBlocks        = 2                // this many 403s in a row stops the site
	testRequestPause = time.Minute      // others wait this long for the test request
)

var (
	// ErrPaused means the site must be left alone for now. Release the URL.
	ErrPaused = errors.New("site is paused")
	// ErrBlocked means the site keeps refusing us. Stop crawling it: only a
	// person should decide to continue, by calling Unblock.
	ErrBlocked = errors.New("site is blocking the crawler")
)

// Wait blocks until the caller may send one request to the site. Call it before
// every request. All workers, in every process, share one timetable, so adding
// workers never sends requests faster.
func (q *Queue) Wait(ctx context.Context, host string) error {
	// Reserve the next free time and move the timetable on for everyone else.
	// After a block, one worker sends a test request. The short pause set here
	// keeps the others away until Succeeded or Blocked reports the answer.
	var delay time.Duration
	var testing bool
	err := q.pool.QueryRow(ctx, `
		UPDATE sites
		SET next_request_at = greatest(next_request_at, now()) + request_interval,
		    paused_until = CASE WHEN consecutive_blocks > 0 THEN now() + $2::interval END
		WHERE host = $1 AND (paused_until IS NULL OR paused_until <= now())
		RETURNING greatest(next_request_at - request_interval - clock_timestamp(), '0'),
		          consecutive_blocks > 0`,
		host, testRequestPause).Scan(&delay, &testing)
	if errors.Is(err, pgx.ErrNoRows) {
		return q.pauseReason(ctx, host)
	}
	if err != nil {
		return fmt.Errorf("reserve request time: %w", err)
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
	}
	if testing {
		return nil
	}
	// The site may have been paused while we slept.
	return q.pauseReason(ctx, host)
}

// pauseReason returns ErrPaused or ErrBlocked, or nil if the site isn't paused.
func (q *Queue) pauseReason(ctx context.Context, host string) error {
	var paused bool
	var blocks int
	err := q.pool.QueryRow(ctx, `
		SELECT coalesce(paused_until > now(), false), consecutive_blocks
		FROM sites WHERE host = $1`, host).Scan(&paused, &blocks)
	switch {
	case err != nil:
		return fmt.Errorf("check site %s: %w", host, err)
	case blocks >= maxBlocks:
		return ErrBlocked
	case paused:
		return ErrPaused
	}
	return nil
}

// Succeeded reports a normal response. If it answers the test request, the site
// is open again. Late replies to requests sent before the block change nothing,
// because the pause still has more than testRequestPause to run.
func (q *Queue) Succeeded(ctx context.Context, host string) error {
	_, err := q.pool.Exec(ctx, `
		UPDATE sites SET consecutive_blocks = 0, paused_until = NULL
		WHERE host = $1 AND consecutive_blocks > 0
		  AND paused_until <= now() + $2::interval`,
		host, testRequestPause)
	if err != nil {
		return fmt.Errorf("reopen site: %w", err)
	}
	return nil
}

// TooManyRequests reports a 429. The site is paused for retryAfter, the time it
// asked for, or defaultPause if that is 0. It then continues at half speed.
// Several workers may report the same slowdown, but only the first one counts.
func (q *Queue) TooManyRequests(ctx context.Context, host string, retryAfter time.Duration) error {
	if retryAfter <= 0 {
		retryAfter = defaultPause
	}
	_, err := q.pool.Exec(ctx, `
		UPDATE sites
		SET request_interval = CASE
		        WHEN paused_until > now() THEN request_interval
		        ELSE greatest(request_interval, least(request_interval * 2, $3::interval)) END,
		    paused_until = greatest(paused_until, now() + $2::interval)
		WHERE host = $1`,
		host, retryAfter, slowestInterval)
	if err != nil {
		return fmt.Errorf("slow down site: %w", err)
	}
	return nil
}

// Blocked reports a 403. The first one pauses the site, then one request tests
// it. If that is refused too, the site stays closed and Blocked returns
// ErrBlocked. Replies to requests sent before the pause don't count again.
func (q *Queue) Blocked(ctx context.Context, host string) error {
	_, err := q.pool.Exec(ctx, `
		UPDATE sites
		SET consecutive_blocks = consecutive_blocks + 1,
		    paused_until = CASE WHEN consecutive_blocks + 1 >= $4 THEN 'infinity'
		                        ELSE now() + $2::interval END
		WHERE host = $1
		  AND (consecutive_blocks = 0 OR paused_until <= now() + $3::interval)`,
		host, blockPause, testRequestPause, maxBlocks)
	if err != nil {
		return fmt.Errorf("pause site: %w", err)
	}
	if err := q.pauseReason(ctx, host); !errors.Is(err, ErrPaused) {
		return err
	}
	return nil
}

// Unblock reopens a site after a person has sorted out why it refused us.
func (q *Queue) Unblock(ctx context.Context, host string) error {
	_, err := q.pool.Exec(ctx,
		"UPDATE sites SET consecutive_blocks = 0, paused_until = NULL WHERE host = $1", host)
	if err != nil {
		return fmt.Errorf("unblock site: %w", err)
	}
	return nil
}

// SetInterval sets the time between requests to a site, adding the site if it
// is new. It undoes any slowing down by TooManyRequests.
func (q *Queue) SetInterval(ctx context.Context, host string, interval time.Duration) error {
	_, err := q.pool.Exec(ctx, `
		INSERT INTO sites (host, request_interval) VALUES ($1, $2)
		ON CONFLICT (host) DO UPDATE SET request_interval = excluded.request_interval`,
		host, interval)
	if err != nil {
		return fmt.Errorf("set request interval: %w", err)
	}
	return nil
}

// Sites returns the host of every site in the database.
func (q *Queue) Sites(ctx context.Context) ([]string, error) {
	return q.hosts(ctx, 0)
}

// BlockedSites returns the sites that stay closed until Unblock is called.
func (q *Queue) BlockedSites(ctx context.Context) ([]string, error) {
	return q.hosts(ctx, maxBlocks)
}

func (q *Queue) hosts(ctx context.Context, minBlocks int) ([]string, error) {
	rows, err := q.pool.Query(ctx,
		"SELECT host FROM sites WHERE consecutive_blocks >= $1 ORDER BY host", minBlocks)
	if err != nil {
		return nil, fmt.Errorf("list sites: %w", err)
	}
	hosts, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("list sites: %w", err)
	}
	return hosts, nil
}
