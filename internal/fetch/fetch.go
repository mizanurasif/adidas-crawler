// Package fetch downloads pages. This file defines the interface the fetchers share.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Fetcher downloads one page. Implementations are safe for use by many workers.
//
// The error says what to do next:
//   - ErrNotFound: skip the URL
//   - ErrUnusable: fail the URL, because trying again won't help
//   - ErrBlocked: pause the whole site
//   - *RateLimitError: pause the whole site for the time it asks for
//   - context.Canceled: we are shutting down, so release the URL
//   - anything else, such as a timeout or a 5xx: try the URL again later
//
// Fetch does not wait between requests or check robots.txt. The caller does.
type Fetcher interface {
	Fetch(ctx context.Context, url string) (Page, error)
}

// Page is a successful response.
type Page struct {
	StatusCode int
	FinalURL   string // after redirects
	Body       []byte
}

var (
	ErrNotFound = errors.New("page does not exist")
	ErrUnusable = errors.New("page can't be used")
	ErrBlocked  = errors.New("site refused the request")
)

// RateLimitError means the site asked us to slow down.
type RateLimitError struct {
	RetryAfter time.Duration // 0 if the site didn't say how long
}

func (e *RateLimitError) Error() string {
	if e.RetryAfter == 0 {
		return "site asked us to slow down"
	}
	return fmt.Sprintf("site asked us to wait %s", e.RetryAfter)
}
