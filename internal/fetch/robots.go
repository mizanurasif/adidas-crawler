package fetch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/temoto/robotstxt"
)

// ErrNoRobots means robots.txt exists or may exist, but we couldn't read it. We
// don't know the site's rules, so don't crawl it without permission.
var ErrNoRobots = errors.New("can't read robots.txt")

// Robots holds a site's rules for crawlers.
type Robots struct {
	rules *robotstxt.Group
}

// LoadRobots reads the robots.txt of the site that siteURL belongs to. A site
// without one allows everything.
func LoadRobots(ctx context.Context, f Fetcher, siteURL string) (*Robots, error) {
	u, err := url.Parse(siteURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoRobots, err)
	}
	address := u.Scheme + "://" + u.Host + "/robots.txt"

	page, err := f.Fetch(ctx, address)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("%w: %w", ErrNoRobots, err)
	}
	// A web page here is an error page, not a set of rules. Reading it as rules
	// would find none and wrongly allow everything.
	if bytes.HasPrefix(bytes.TrimSpace(page.Body), []byte("<")) {
		return nil, fmt.Errorf("%w: %s is a web page", ErrNoRobots, address)
	}

	data, err := robotstxt.FromBytes(page.Body)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoRobots, err)
	}
	return &Robots{rules: data.FindGroup(userAgent)}, nil
}

// Allowed reports whether the rules let us fetch the URL.
func (r *Robots) Allowed(rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && r.rules.Test(u.RequestURI())
}

// CrawlDelay is the time the site wants between requests, or 0 if it doesn't say.
func (r *Robots) CrawlDelay() time.Duration {
	return r.rules.CrawlDelay
}

// AllowAll returns rules that allow everything, for a site that has given us
// permission.
func AllowAll() *Robots {
	return &Robots{rules: &robotstxt.Group{}}
}
