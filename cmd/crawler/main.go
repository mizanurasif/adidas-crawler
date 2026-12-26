// Command crawler runs the crawl, status, retry-failed, reparse and export commands.
package main

import (
	"adidas-crawler/internal/config"
	"adidas-crawler/internal/store"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
)

func main() {
	// Ctrl+C cancels ctx, which stops any running database query.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	//os.Args[1:] holds the actual user-supplied arguments
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}

}
func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("missing command, try: crawler status")
	}

	cfg, err := config.Load(".env")
	if err != nil {
		return err
	}
	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	switch args[0] {
	case "status":
		return status(ctx, db)
	default:
		return fmt.Errorf("unknown command %q, try: crawler status", args[0])
	}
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
