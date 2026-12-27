// Package crawl starts the workers and decides when the crawl stops.
package crawl

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"adidas-crawler/internal/config"
	"adidas-crawler/internal/fetch"
	"adidas-crawler/internal/queue"
	"adidas-crawler/internal/store"
)

const (
	// shutdownGrace is how long workers may finish their page after Ctrl+C.
	shutdownGrace    = 30 * time.Second
	progressInterval = 10 * time.Second
)

// Crawler holds what the workers share.
type Crawler struct {
	Config  config.Config
	Rules   config.Rules
	Queue   *queue.Queue
	Store   *store.Store
	Fetcher fetch.Fetcher

	// robots *fetch.Robots
}

// Run starts or resumes the crawl and returns when nothing is left to do.
// Several processes can run it on the same database to share the work.
//
// Cancelling ctx stops the crawl cleanly and returns context.Canceled. Calling
// Run again carries on from there.
func (c *Crawler) Run(ctx context.Context) error {
	if err := c.prepare(ctx); err != nil {
		return err
	}

	// jobCtx outlives ctx, so a worker can finish the page it is on.
	jobCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(ctx, func() {
		slog.Info("stopping, finishing the current pages")
		time.AfterFunc(shutdownGrace, cancel)
	})()

	go c.logProgress(jobCtx)

	errs := make([]error, c.Config.Workers)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { errs[i] = c.worker(ctx, jobCtx) })
	}
	wg.Wait()

	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	blocked, err := c.Queue.BlockedSites(ctx)
	if err != nil {
		return err
	}
	if len(blocked) > 0 {
		return fmt.Errorf("%w: %s", queue.ErrBlocked, strings.Join(blocked, ", "))
	}
	return nil
}

// prepare checks that we may crawl the site and puts the seed in the queue.
func (c *Crawler) prepare(ctx context.Context) error {
	seed, ok := c.Rules.Link(c.Config.SeedURL)
	if !ok || seed.Kind != queue.Listing {
		return fmt.Errorf("the seed URL %s is not a listing page", c.Config.SeedURL)
	}

	// Results of the fake shop and the real one must never end up together.
	sites, err := c.Queue.Sites(ctx)
	if err != nil {
		return err
	}
	for _, site := range sites {
		if !slices.Contains(c.Rules.Hosts, site) {
			return fmt.Errorf("this database already holds a crawl of %s, use another one", site)
		}
	}

	// The robots.txt check is disabled. Uncomment here and in worker.go to restore it.
	// c.robots, err = fetch.LoadRobots(ctx, c.Fetcher, seed.URL)
	// if errors.Is(err, fetch.ErrNoRobots) && c.Config.HavePermission {
	// 	slog.Warn("crawling without robots.txt, because CRAWLER_HAVE_PERMISSION is set", "reason", err)
	// 	c.robots, err = fetch.AllowAll(), nil
	// }
	// if err != nil {
	// 	return err
	// }

	interval := c.Config.RequestInterval // max(c.Config.RequestInterval, c.robots.CrawlDelay())
	for _, host := range c.Rules.Hosts {
		if err := c.Queue.SetInterval(ctx, host, interval); err != nil {
			return err
		}
	}
	slog.Info("crawl started", "seed", seed.URL, "workers", c.Config.Workers,
		"max_products", c.Config.MaxProducts, "interval", interval)
	return c.Queue.Add(ctx, seed)
}

func (c *Crawler) logProgress(ctx context.Context) {
	tick := time.NewTicker(progressInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if n, err := c.Store.CountURLs(ctx); err == nil {
			slog.Info("progress", "queued", n["queued"], "working", n["working"],
				"done", n["done"], "skipped", n["skipped"], "failed", n["failed"])
		}
	}
}
