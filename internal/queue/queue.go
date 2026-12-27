// Package queue stores the URLs to crawl and hands them to workers.
package queue

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Kind is the type of page a URL leads to.
type Kind string

const (
	Listing Kind = "listing"
	Product Kind = "product"
	Reviews Kind = "reviews"
)

// priority decides what is crawled first: the lowest number wins. Listings come
// last, so we only fetch more of them when we run out of products.
var priority = map[Kind]int{Reviews: 1, Product: 2, Listing: 3}

// LeaseTime is how long a worker may hold a URL before others can take it.
const LeaseTime = 2 * time.Minute

var (
	// ErrNoJob means no URL is ready now. One may become ready later.
	ErrNoJob = errors.New("no URL is ready")
	// ErrLeaseLost means another worker has taken over the URL.
	ErrLeaseLost = errors.New("another worker has taken this URL")
)

// Link is a URL to add to the queue.
type Link struct {
	URL       string // already normalized
	Host      string
	Kind      Kind
	ProductNo string // empty only for listings
}

// Job is a URL that a worker has claimed.
type Job struct {
	Link
	ID       int64
	Attempts int
	token    string // proves this worker still holds the URL
}

// Queue is safe for use by many workers.
type Queue struct {
	pool        *pgxpool.Pool
	maxProducts int
}

// New returns a queue that hands out at most maxProducts products.
func New(pool *pgxpool.Pool, maxProducts int) *Queue {
	return &Queue{pool: pool, maxProducts: maxProducts}
}

// Add puts starting URLs in the queue. URLs already there are left alone.
func (q *Queue) Add(ctx context.Context, links ...Link) error {
	return pgx.BeginFunc(ctx, q.pool, func(tx pgx.Tx) error {
		return addLinks(ctx, tx, links, nil)
	})
}

// Claim gives the caller the next URL. A URL whose worker crashed is offered
// again once its lease runs out. Paused sites are left out, and once every
// product slot is taken, so are new products and listings.
func (q *Queue) Claim(ctx context.Context) (Job, error) {
	for {
		j, ok, err := q.tryClaim(ctx)
		if err != nil {
			return Job{}, err
		}
		if ok {
			return j, nil
		}
	}
}

// errNoSlot cancels a claim when another worker took the last product slot.
var errNoSlot = errors.New("no product slot left")

// tryClaim returns false if the URL it picked can't be used, and the caller
// should try again for another one.
func (q *Queue) tryClaim(ctx context.Context) (j Job, ok bool, err error) {
	err = pgx.BeginFunc(ctx, q.pool, func(tx pgx.Tx) error {
		// SKIP LOCKED makes simultaneous workers pass over each other's rows, so
		// they never wait for a URL and never get the same one.
		var hasSlot bool
		err := tx.QueryRow(ctx, `
			UPDATE urls
			SET status = 'working', attempts = attempts + 1,
			    lease_token = gen_random_uuid(), lease_until = now() + $1::interval
			WHERE id = (
				SELECT id FROM urls
				WHERE ((status = 'queued'  AND next_attempt_at <= now())
				    OR (status = 'working' AND lease_until < now()))
				  AND (kind = 'reviews' OR has_product_slot
				    OR (SELECT product_slots_used FROM crawl_state) < $2)
				  AND NOT EXISTS (
					SELECT FROM sites
					WHERE sites.host = urls.host AND paused_until > now())
				ORDER BY priority, id
				FOR UPDATE SKIP LOCKED
				LIMIT 1)
			RETURNING id, url, host, kind, coalesce(product_no, ''), attempts,
			          lease_token::text, has_product_slot`,
			LeaseTime, q.maxProducts,
		).Scan(&j.ID, &j.URL, &j.Host, &j.Kind, &j.ProductNo, &j.Attempts, &j.token, &hasSlot)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoJob
		}
		if err != nil {
			return fmt.Errorf("claim URL: %w", err)
		}

		// Retry stops at maxAttempts, so this URL's worker must have crashed
		// on its last attempt. Don't let it bring down another one.
		if j.Attempts > maxAttempts {
			return giveUp(ctx, tx, j, "failed", "the worker stopped during the last attempt")
		}

		if j.Kind == Product && !hasSlot {
			got, err := q.takeSlot(ctx, tx, j.ID)
			if err != nil {
				return err
			}
			if !got {
				return errNoSlot // undoes the claim
			}
		}
		ok = true
		return nil
	})
	if errors.Is(err, errNoSlot) {
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, err
	}
	return j, ok, nil
}

// Extend restarts the lease, for a worker that needs more time.
func (q *Queue) Extend(ctx context.Context, j Job) error {
	tag, err := q.pool.Exec(ctx, `
                UPDATE urls SET lease_until = now() + $3::interval
                WHERE id = $1 AND lease_token = $2`,
		j.ID, j.token, LeaseTime)
	if err != nil {
		return fmt.Errorf("extend lease: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// Done finishes a URL, queues the links found on it and calls save to store its
// data. All of it happens in one transaction: either everything is kept or
// nothing is. save may be nil.
func (q *Queue) Done(ctx context.Context, j Job, found []Link, save func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, q.pool, func(tx pgx.Tx) error {
		// Check the lease first. A slow worker whose URL was given to someone
		// else stops here, before it can overwrite newer data.
		tag, err := tx.Exec(ctx, `
                        UPDATE urls
                        SET status = 'done', finished_at = now(), last_error = NULL,
                            lease_token = NULL, lease_until = NULL
                        WHERE id = $1 AND lease_token = $2`,
			j.ID, j.token)
		if err != nil {
			return fmt.Errorf("finish URL: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrLeaseLost
		}
		if err := addLinks(ctx, tx, found, &j.ID); err != nil {
			return err
		}
		if save == nil {
			return nil
		}
		return save(tx)
	})
}

// AddDone saves the data of a product page that we didn't have to crawl. The
// product gets a slot, so a later crawl doesn't fetch it again and still stops
// at the limit. If the product is already known, only its data is replaced.
func (q *Queue) AddDone(ctx context.Context, link Link, save func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, q.pool, func(tx pgx.Tx) error {
		if err := addLinks(ctx, tx, []Link{link}, nil); err != nil {
			return err
		}
		var id int64
		var status string
		var hasSlot bool
		err := tx.QueryRow(ctx, `
			SELECT id, status, has_product_slot FROM urls
			WHERE product_no = $1 AND kind = 'product' FOR UPDATE`, link.ProductNo).Scan(&id, &status, &hasSlot)
		if err != nil {
			return fmt.Errorf("find %s: %w", link.URL, err)
		}
		if status == "working" {
			return fmt.Errorf("product %s is being crawled now", link.ProductNo)
		}
		if !hasSlot {
			got, err := q.takeSlot(ctx, tx, id)
			if err != nil {
				return err
			}
			if !got {
				return fmt.Errorf("the limit of %d products is reached", q.maxProducts)
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE urls SET status = 'done', finished_at = now(), last_error = NULL
			WHERE id = $1`, id); err != nil {
			return fmt.Errorf("finish %s: %w", link.URL, err)
		}
		return save(tx)
	})
}

// addLinks inserts links, skipping any URL or product that is already queued.
func addLinks(ctx context.Context, tx pgx.Tx, links []Link, foundOn *int64) error {
	// Two workers often find the same links. Inserting in the same order stops
	// each from waiting for the other forever (a deadlock).
	links = slices.Clone(links)
	slices.SortFunc(links, func(a, b Link) int {
		return strings.Compare(a.Host+a.URL, b.Host+b.URL)
	})

	host := ""
	for _, l := range links {
		if l.Host != host {
			host = l.Host
			if _, err := tx.Exec(ctx,
				"INSERT INTO sites (host) VALUES ($1) ON CONFLICT DO NOTHING", host); err != nil {
				return fmt.Errorf("add site %s: %w", host, err)
			}
		}
		if _, err := tx.Exec(ctx, `
                        INSERT INTO urls (url, host, kind, product_no, priority, found_on)
                        VALUES ($1, $2, $3, nullif($4, ''), $5, $6)
                        ON CONFLICT DO NOTHING`,
			l.URL, l.Host, l.Kind, l.ProductNo, priority[l.Kind], foundOn); err != nil {
			return fmt.Errorf("add URL %s: %w", l.URL, err)
		}
	}
	return nil
}
