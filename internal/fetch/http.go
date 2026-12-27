package fetch

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"
)

const (
	// userAgent says honestly what we are. robots.txt rules are matched to it.
	userAgent = "product-crawler/1.0"

	// requestTimeout covers the whole download. It must stay below the queue's
	// one-minute test request pause and two-minute lease.
	requestTimeout = 30 * time.Second
	maxBodySize    = 10 << 20 // 10 MB
	maxRedirects   = 5
)

// blockText appears on the page Adidas shows to visitors it refuses. Sites
// sometimes send such a page with status 200, as if nothing were wrong.
var blockText = []byte("unable to give you access to our site")

// HTTP fetches pages with plain HTTP requests.
type HTTP struct {
	client *http.Client
}

// NewHTTP returns a fetcher that follows redirects only to the allowed hosts,
// so a link can't lead the crawl to another website. A host includes its port,
// if it has one.
func NewHTTP(allowedHosts ...string) *HTTP {
	return &HTTP{client: &http.Client{
		Timeout: requestTimeout,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return fmt.Errorf("%w: more than %d redirects", ErrUnusable, maxRedirects)
			}
			if !slices.Contains(allowedHosts, r.URL.Host) {
				return fmt.Errorf("%w: redirects to another site, %s", ErrUnusable, r.URL.Host)
			}
			return nil
		},
	}}
}

// Fetch implements Fetcher.
func (h *HTTP) Fetch(ctx context.Context, url string) (Page, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Page{}, fmt.Errorf("%w: %w", ErrUnusable, err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "ja")

	res, err := h.client.Do(req)
	if err != nil {
		return Page{}, err // already includes the URL
	}
	defer res.Body.Close()

	// Read error pages too: the connection can only be reused once the body has
	// been read. One byte over the limit is enough to know a page is too big.
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBodySize+1))
	if err != nil {
		return Page{}, fmt.Errorf("read %s: %w", url, err)
	}

	if err := checkStatus(res); err != nil {
		return Page{}, err
	}
	if len(body) > maxBodySize {
		return Page{}, fmt.Errorf("%w: larger than %d MB", ErrUnusable, maxBodySize>>20)
	}
	if bytes.Contains(body, blockText) {
		return Page{}, fmt.Errorf("%w: block page with status %d", ErrBlocked, res.StatusCode)
	}
	return Page{StatusCode: res.StatusCode, FinalURL: res.Request.URL.String(), Body: body}, nil
}

// checkStatus turns a status code into one of the errors listed on Fetcher.
func checkStatus(res *http.Response) error {
	switch code := res.StatusCode; {
	case code == http.StatusOK:
		return nil
	case code == http.StatusNotFound, code == http.StatusGone:
		return fmt.Errorf("%w: status %d", ErrNotFound, code)
	case code == http.StatusForbidden:
		return fmt.Errorf("%w: status %d", ErrBlocked, code)
	case code == http.StatusTooManyRequests:
		return &RateLimitError{RetryAfter: retryAfter(res.Header.Get("Retry-After"))}
	case code >= 500, code == http.StatusRequestTimeout:
		return fmt.Errorf("temporary error: status %d", code)
	default:
		return fmt.Errorf("%w: status %d", ErrUnusable, code)
	}
}

// retryAfter reads a Retry-After header, which holds either a number of seconds
// or a date. It returns 0 if the header is missing, invalid or in the past.
func retryAfter(header string) time.Duration {
	if seconds, err := strconv.Atoi(header); err == nil {
		return max(0, time.Duration(seconds)*time.Second)
	}
	if date, err := http.ParseTime(header); err == nil {
		return max(0, time.Until(date))
	}
	return 0
}
