// Command crawler runs the crawl, import, export, status, retry-failed and
// unblock commands.
package main

import (
	"adidas-crawler/internal/config"
	"adidas-crawler/internal/crawl"
	"adidas-crawler/internal/export"
	"adidas-crawler/internal/fetch"
	"adidas-crawler/internal/queue"
	"adidas-crawler/internal/store"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
)

const commands = "crawl, import, export, status, retry-failed, unblock"

func main() {
	// Ctrl+C cancels ctx, which stops any running database query.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	// After the first Ctrl+C, restore the default, so a second one quits at once.
	context.AfterFunc(ctx, stop)
	//os.Args[1:] holds the actual user-supplied arguments
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}

}
func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("missing command, use one of: " + commands)
	}

	cfg, err := config.Load(".env")
	if err != nil {
		return err
	}
	if args[0] == "crawl" {
		if err := crawlFlags(&cfg, args[1:]); err != nil {
			return err
		}
	}

	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	q := queue.New(db.Pool(), cfg.MaxProducts)

	switch args[0] {
	case "crawl":
		return runCrawl(ctx, cfg, db, q)
	case "import":
		return importPages(ctx, cfg, q, args[1:])
	case "export":
		return exportWorkbook(ctx, db, args[1:])
	case "status":
		return status(ctx, db)
	case "retry-failed":
		n, err := q.RetryFailed(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("%d failed URLs put back in the queue\n", n)
		return nil
	case "unblock":
		return unblock(ctx, q)
	default:
		return fmt.Errorf("unknown command %q, use one of: %s", args[0], commands)
	}
}

// crawlFlags lets the command line override settings for one crawl.
func crawlFlags(cfg *config.Config, args []string) error {
	flags := flag.NewFlagSet("crawl", flag.ExitOnError)
	flags.StringVar(&cfg.SeedURL, "seed", cfg.SeedURL, "page the crawl starts from")
	flags.IntVar(&cfg.Workers, "workers", cfg.Workers, "URLs processed at the same time")
	flags.IntVar(&cfg.MaxProducts, "max-products", cfg.MaxProducts, "stop after this many products")
	flags.DurationVar(&cfg.RequestInterval, "interval", cfg.RequestInterval, "time between requests to the site")
	flags.Parse(args) // exits if a flag is wrong
	return cfg.Validate()
}

func runCrawl(ctx context.Context, cfg config.Config, db *store.Store, q *queue.Queue) error {
	rules, err := config.RulesFor(cfg.SeedURL)
	if err != nil {
		return err
	}
	c := crawl.Crawler{Config: cfg, Rules: rules, Queue: q, Store: db, Fetcher: fetch.NewHTTP(rules.Hosts...)}

	err = c.Run(ctx)
	switch {
	case errors.Is(err, context.Canceled):
		fmt.Println("stopped, run the same command again to carry on")
		return nil
	case errors.Is(err, queue.ErrBlocked):
		return fmt.Errorf("%w (once that is sorted out, run: crawler unblock)", err)
	case errors.Is(err, fetch.ErrNoRobots):
		return fmt.Errorf("%w (if the site's owner has given permission, set CRAWLER_HAVE_PERMISSION=true)", err)
	case err != nil:
		return err
	}
	fmt.Println("crawl finished")
	return status(ctx, db)
}

// importPages reads product pages saved from a browser. It sends no requests.
func importPages(ctx context.Context, cfg config.Config, q *queue.Queue, args []string) error {
	flags := flag.NewFlagSet("import", flag.ExitOnError)
	dir := flags.String("dir", "output/pages", "folder with the saved .html files")
	flags.Parse(args)

	rules, err := config.RulesFor(cfg.SeedURL)
	if err != nil {
		return err
	}
	n, err := crawl.Import(ctx, q, rules, *dir)
	fmt.Printf("%d pages imported from %s\n", n, *dir)
	return err
}

func exportWorkbook(ctx context.Context, db *store.Store, args []string) error {
	flags := flag.NewFlagSet("export", flag.ExitOnError)
	out := flags.String("out", "output/products.xlsx", "file to write")
	flags.Parse(args)

	n, err := export.Workbook(ctx, db.Pool(), *out)
	if err != nil {
		return err
	}
	fmt.Printf("%d products written to %s\n", n, *out)
	return nil
}

func unblock(ctx context.Context, q *queue.Queue) error {
	sites, err := q.BlockedSites(ctx)
	if err != nil {
		return err
	}
	for _, site := range sites {
		if err := q.Unblock(ctx, site); err != nil {
			return err
		}
		fmt.Println("unblocked", site)
	}
	return nil
}

func status(ctx context.Context, db *store.Store) error {
	counts, err := db.CountURLs(ctx)
	if err != nil {
		return err
	}
	for _, state := range []string{"queued", "working", "done", "skipped", "failed"} {
		fmt.Printf("%-8s %d\n", state, counts[state])
	}
	return nil
}
