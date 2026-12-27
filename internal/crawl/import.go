package crawl

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"adidas-crawler/internal/config"
	"adidas-crawler/internal/fetch"
	"adidas-crawler/internal/parse"
	"adidas-crawler/internal/queue"
)

// Import reads product pages saved from a browser and saves their data, just as
// a crawl would. It returns how many it saved. A page it can't read doesn't stop
// the others: the error lists all of them.
//
// Importing a page again replaces its data, so it can be repeated after every
// change to the parsers.
func Import(ctx context.Context, q *queue.Queue, rules config.Rules, dir string) (int, error) {
	pages, err := fetch.ReadSaved(dir)
	if err != nil {
		return 0, err
	}
	saved := 0
	var errs []error
	for _, p := range pages {
		if err := importPage(ctx, q, rules, p); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p.ProductNo, err))
			continue
		}
		saved++
	}
	return saved, errors.Join(errs...)
}

func importPage(ctx context.Context, q *queue.Queue, rules config.Rules, p fetch.SavedPage) error {
	address, err := parse.Address(bytes.NewReader(p.Body))
	if err != nil {
		return err
	}
	// This also catches block pages, which have no address, and wrong file names.
	link, ok := rules.Link(address)
	if !ok || link.Kind != queue.Product || link.ProductNo != p.ProductNo {
		return fmt.Errorf("this is not the page of product %s (its address is %q)", p.ProductNo, address)
	}
	save, err := readPage(ctx, queue.Job{Link: link}, p.Page(link.URL))
	if err != nil {
		return err
	}
	return q.AddDone(ctx, link, save)
}
