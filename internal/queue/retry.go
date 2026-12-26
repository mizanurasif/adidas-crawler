package queue

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	maxAttempts = 5
	firstDelay  = 30 * time.Second
)

// Retry puts a URL back after a problem that may go away, such as a timeout or
// a 5xx error. After maxAttempts tries it fails for good.
func (q *Queue) Retry(ctx context.Context, j Job, cause error) error {
	if j.Attempts >= maxAttempts {
		return q.Fail(ctx, j, cause)
	}
	tag, err := q.pool.Exec(ctx, `
		UPDATE urls
		SET status = 'queued', next_attempt_at = now() + $3::interval, last_error = $4,
		    lease_token = NULL, lease_until = NULL
		WHERE id = $1 AND lease_token = $2`,
		j.ID, j.token, retryDelay(j.Attempts), cause.Error())
	if err != nil {
		return fmt.Errorf("retry URL: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// Release puts a URL back without counting the attempt. Use it when the URL is
// not at fault: the site is paused, or the crawler is shutting down.
func (q *Queue) Release(ctx context.Context, j Job) error {
	tag, err := q.pool.Exec(ctx, `
		UPDATE urls
		SET status = 'queued', attempts = attempts - 1,
		    lease_token = NULL, lease_until = NULL
		WHERE id = $1 AND lease_token = $2`,
		j.ID, j.token)
	if err != nil {
		return fmt.Errorf("release URL: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// Fail gives up on a URL that should have worked, such as a page the parser
// can't read. RetryFailed can bring it back.
func (q *Queue) Fail(ctx context.Context, j Job, cause error) error {
	return pgx.BeginFunc(ctx, q.pool, func(tx pgx.Tx) error {
		return giveUp(ctx, tx, j, "failed", cause.Error())
	})
}

// Skip gives up on a URL that has nothing to crawl, such as a 404.
func (q *Queue) Skip(ctx context.Context, j Job, reason string) error {
	return pgx.BeginFunc(ctx, q.pool, func(tx pgx.Tx) error {
		return giveUp(ctx, tx, j, "skipped", reason)
	})
}

// RetryFailed puts every failed URL back in the queue with a fresh set of
// attempts, and returns how many there were.
func (q *Queue) RetryFailed(ctx context.Context) (int64, error) {
	tag, err := q.pool.Exec(ctx, `
		UPDATE urls
		SET status = 'queued', attempts = 0, next_attempt_at = now(), finished_at = NULL
		WHERE status = 'failed'`)
	if err != nil {
		return 0, fmt.Errorf("retry failed URLs: %w", err)
	}
	return tag.RowsAffected(), nil
}

// giveUp ends a URL without data and frees its product slot.
func giveUp(ctx context.Context, tx pgx.Tx, j Job, status, reason string) error {
	tag, err := tx.Exec(ctx, `
		UPDATE urls
		SET status = $3, last_error = $4, finished_at = now(),
		    lease_token = NULL, lease_until = NULL
		WHERE id = $1 AND lease_token = $2`,
		j.ID, j.token, status, reason)
	if err != nil {
		return fmt.Errorf("mark URL %s: %w", status, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return returnSlot(ctx, tx, j.ID)
}

// retryDelay doubles the wait each time: about 30s, 1m, 2m, then 4m. The random
// 20% either way stops URLs that failed together from all retrying together.
func retryDelay(attempts int) time.Duration {
	delay := firstDelay << (attempts - 1)
	return time.Duration(float64(delay) * (0.8 + 0.4*rand.Float64()))
}
