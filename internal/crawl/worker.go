package crawl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/jackc/pgx/v5"

	"adidas-crawler/internal/fetch"
	"adidas-crawler/internal/parse"
	"adidas-crawler/internal/queue"
	"adidas-crawler/internal/store"
)

const (
	idleWait       = 500 * time.Millisecond // between checks when no URL is ready
	settleTimeout  = 10 * time.Second       // for recording what happened to a URL
	maxClaimErrors = 8                      // in a row, about 2 minutes, before giving up
)

var (
	errDisallowed = errors.New("robots.txt doesn't allow it")
	errParse      = errors.New("can't parse page")
)

// work processes URLs until none are left or ctx is cancelled.
func (c *Crawler) worker(ctx, jobCtx context.Context) error {
	claimErrors := 0
	for ctx.Err() == nil {
		//1. Got a URL → c.process(...), then claim the next one.
		//2. None ready (ErrNoJob) → ask HasWork. If nothing is left, the worker ends. Otherwise it waits half a second and tries again, because another worker may add links or a retry may be due.
		//3. Database error → wait 1, 2, 4, 8, 16, then 30 seconds between tries. After 8 failures in a row, return the error.
		job, err := c.Queue.Claim(ctx)
		switch {
		case err == nil:
			claimErrors = 0
			c.process(ctx, jobCtx, job)

		case errors.Is(err, queue.ErrNoJob):
			claimErrors = 0
			// Others may still add links, or a retry may be waiting. If this
			// check fails, the next Claim reports the problem.
			if more, err := c.Queue.HasWork(ctx); err == nil && !more {
				return nil
			}
			sleep(ctx, idleWait)

		case ctx.Err() == nil: // the database is probably down
			claimErrors++
			if claimErrors >= maxClaimErrors {
				return err
			}
			wait := min(time.Second<<(claimErrors-1), 30*time.Second)
			slog.Warn("can't reach the queue", "retry_in", wait, "error", err)
			sleep(ctx, wait)
		}
	}
	return nil
}

// process crawls one URL and records the result.
func (c *Crawler) process(ctx, jobCtx context.Context, job queue.Job) {
	jobCtx, cancel := context.WithCancel(jobCtx)
	defer cancel()
	//1. Lease: keepLease starts in the background and extends the 2-minute lease every 30 seconds.
	go c.keepLease(jobCtx, cancel, job)

	result := c.crawl(ctx, jobCtx, job)
	if result == nil {
		return // crawl has already marked it done
	}

	// The result must be recorded even if the job was cancelled.
	settleCtx, done := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer done()
	err := c.settle(settleCtx, job, result)
	if err != nil && !errors.Is(err, queue.ErrLeaseLost) {
		// Not serious: the URL is offered again when its lease runs out.
		slog.Warn("can't record result", "url", job.URL, "result", result, "error", err)
	}
}

// crawl fetches the page, unless we already have it, then saves it and queues
// the links on it. ctx ends when we are shutting down, jobCtx when this job
// must stop at once.
func (c *Crawler) crawl(ctx, jobCtx context.Context, job queue.Job) error {
	//2. Saved page? If an earlier worker crashed after downloading the page, use that copy and go to step 7
	// A saved page means an earlier worker stopped after fetching it.
	page, saved, err := c.Store.LoadPage(jobCtx, job.ID)
	if err != nil {
		return err
	}
	if !saved {

		if page, err = c.fetch(ctx, jobCtx, job); err != nil {
			return err
		}
		//6. Save the raw page.
		if err := c.Store.SavePage(jobCtx, job.ID, page); err != nil {
			return err
		}
	}
	//7. Find links, keeping only those that belong to the crawl.
	links, err := parse.Links(page.Body, page.FinalURL)
	if err != nil {
		return fmt.Errorf("%w: %w", errParse, err)
	}
	// Read the product or the reviews from the page.
	save, err := readPage(jobCtx, job, page)
	if err != nil {
		return fmt.Errorf("%w: %w", errParse, err)
	}
	//8. Done: in one transaction, mark the URL done, add the new links and save the data.
	return c.Queue.Done(jobCtx, job, c.follow(job, links), save)
}

// readPage runs the right parsers for this kind of page. It doesn't save
// anything yet. It returns a function that does, and the queue calls it inside
// the transaction that marks the URL as done.
func readPage(ctx context.Context, job queue.Job, page fetch.Page) (func(pgx.Tx) error, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(page.Body))
	if err != nil {
		return nil, err
	}

	switch job.Kind {
	case queue.Product:
		product, err := parse.ProductPage(doc, page.FinalURL)
		if err != nil {
			return nil, err
		}
		sizes, err := parse.SizeChart(doc)
		if err != nil {
			return nil, err
		}
		data := store.ProductData{
			ProductNo: job.ProductNo,
			URL:       page.FinalURL,
			Product:   product,
			Sizes:     sizes,
			Summary:   parse.Summary(doc),
		}
		// Adidas shows the newest reviews on the product page itself.
		reviews, err := parse.Reviews(doc)
		if err != nil {
			return nil, err
		}
		return func(tx pgx.Tx) error {
			if err := store.SaveProduct(ctx, tx, data); err != nil {
				return err
			}
			return store.SaveReviews(ctx, tx, job.ProductNo, reviews)
		}, nil

	case queue.Reviews:
		reviews, err := parse.Reviews(doc)
		if err != nil {
			return nil, err
		}
		return func(tx pgx.Tx) error { return store.SaveReviews(ctx, tx, job.ProductNo, reviews) }, nil

	default:
		return nil, nil // a listing has only links, so there is nothing to save
	}
}

// fetch downloads the page when it is our turn.
func (c *Crawler) fetch(ctx, jobCtx context.Context, job queue.Job) (fetch.Page, error) {
	//3. robots.txt: disabled, see prepare in crawl.go.
	// if !c.robots.Allowed(job.URL) {
	// 	return fetch.Page{}, errDisallowed
	// }
	//4. Rate limit: Wait gives us our turn. All workers share one timetable.
	if err := c.Queue.Wait(ctx, job.Host); err != nil {
		return fetch.Page{}, err
	}
	//5. Download, with a 30-second limit. A product page must contain its product number.
	page, err := c.Fetcher.Fetch(jobCtx, job.URL)
	if err != nil {
		return fetch.Page{}, err
	}

	if err := c.Queue.Succeeded(jobCtx, job.Host); err != nil {
		return fetch.Page{}, err
	}
	// Sites sometimes answer with an empty shell or a home page. Don't save it
	// as if it were the product.
	if job.Kind == queue.Product && !bytes.Contains(page.Body, []byte(job.ProductNo)) {
		return fetch.Page{}, fmt.Errorf("the page doesn't mention product %s", job.ProductNo)
	}
	return page, nil
}

// follow picks the links to queue. Listings lead to products and more listings.
// Other pages lead only to the same product's reviews: the products they show
// are recommendations, which may not be from the men's section.
func (c *Crawler) follow(job queue.Job, urls []string) []queue.Link {
	var links []queue.Link
	for _, u := range urls {
		link, ok := c.Rules.Link(u)
		if !ok {
			continue
		}
		isReview := link.Kind == queue.Reviews
		if job.Kind == queue.Listing && !isReview ||
			job.Kind != queue.Listing && isReview && link.ProductNo == job.ProductNo {
			links = append(links, link)
		}
	}
	return links
}

// settle tells the queue what to do with a URL that didn't succeed.
func (c *Crawler) settle(ctx context.Context, job queue.Job, result error) error {
	var limit *fetch.RateLimitError
	switch {
	case errors.Is(result, queue.ErrLeaseLost):
		return nil // it belongs to another worker now

	case errors.Is(result, queue.ErrPaused), errors.Is(result, queue.ErrBlocked),
		errors.Is(result, context.Canceled):
		return c.Queue.Release(ctx, job)

	case errors.Is(result, fetch.ErrBlocked):
		slog.Warn("the site refused us, pausing it", "url", job.URL, "error", result)
		if err := c.Queue.Blocked(ctx, job.Host); err != nil && !errors.Is(err, queue.ErrBlocked) {
			return err
		}
		return c.Queue.Release(ctx, job)

	case errors.As(result, &limit):
		slog.Warn("slowing down", "url", job.URL, "error", result)
		if err := c.Queue.TooManyRequests(ctx, job.Host, limit.RetryAfter); err != nil {
			return err
		}
		return c.Queue.Release(ctx, job)

	case errors.Is(result, fetch.ErrNotFound):
		// The site answered normally, so it isn't blocking us.
		if err := c.Queue.Succeeded(ctx, job.Host); err != nil {
			return err
		}
		return c.Queue.Skip(ctx, job, result.Error())

	case errors.Is(result, errDisallowed):
		return c.Queue.Skip(ctx, job, result.Error())

	case errors.Is(result, fetch.ErrUnusable), errors.Is(result, errParse):
		slog.Warn("failed", "url", job.URL, "error", result)
		return c.Queue.Fail(ctx, job, result)

	default:
		slog.Warn("will try again", "url", job.URL, "attempt", job.Attempts, "error", result)
		return c.Queue.Retry(ctx, job, result)
	}
}

// keepLease extends the lease while the job runs. If another worker has taken
// the URL, it cancels the job.
func (c *Crawler) keepLease(ctx context.Context, cancel context.CancelFunc, job queue.Job) {
	tick := time.NewTicker(queue.LeaseTime / 4)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if err := c.Queue.Extend(ctx, job); errors.Is(err, queue.ErrLeaseLost) {
			cancel()
			return
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
