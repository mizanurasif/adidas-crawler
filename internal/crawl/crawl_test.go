package crawl

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"adidas-crawler/internal/config"
	"adidas-crawler/internal/fakesite"
	"adidas-crawler/internal/fetch"
	"adidas-crawler/internal/queue"
	"adidas-crawler/internal/store"
	"adidas-crawler/internal/testdb"
)

var ctx = context.Background()

// shop is a fake shop and an empty database to crawl it into.
type shop struct {
	*fakesite.Site
	db      *store.Store
	crawler *Crawler

	mu   sync.Mutex
	hits map[string]int // requests per URL
}

func newShop(t *testing.T, products, maxProducts int, faults fakesite.Faults) *shop {
	t.Helper()
	s := &shop{Site: fakesite.New(products, faults), hits: map[string]int{}}
	handler := s.Handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.URL.String()]++
		s.mu.Unlock()
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	var err error
	if s.db, err = store.Open(ctx, testdb.Address(t)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.db.Close)

	cfg := config.Config{SeedURL: server.URL + "/men", Workers: 8, MaxProducts: maxProducts, RequestInterval: time.Millisecond}
	rules, err := config.RulesFor(cfg.SeedURL)
	if err != nil {
		t.Fatal(err)
	}
	s.crawler = &Crawler{Config: cfg, Rules: rules, Store: s.db,
		Queue: queue.New(s.db.Pool(), maxProducts), Fetcher: fetch.NewHTTP(rules.Hosts...)}
	return s
}

// skipWaiting ends retry delays and pauses early, so tests don't take minutes.
func (s *shop) skipWaiting(t *testing.T) {
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
			s.db.Pool().Exec(ctx, "UPDATE urls SET next_attempt_at = now() WHERE status = 'queued' AND next_attempt_at > now()")
			s.db.Pool().Exec(ctx, "UPDATE sites SET paused_until = now() WHERE paused_until > now() AND paused_until < 'infinity'")
		}
	})
	t.Cleanup(func() { close(stop); wg.Wait() })
}

func (s *shop) run(t *testing.T) {
	t.Helper()
	limited, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := s.crawler.Run(limited); err != nil {
		t.Fatal(err)
	}
}

// saved returns how many finished pages of each product are in the database,
// counting its reviews.
func (s *shop) saved(t *testing.T) map[string]int {
	t.Helper()
	rows, err := s.db.Pool().Query(ctx, `
		SELECT product_no, count(*)::int FROM urls JOIN pages ON url_id = id
		WHERE status = 'done' AND product_no IS NOT NULL GROUP BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	var no string
	var n int
	if _, err := pgx.ForEachRow(rows, []any{&no, &n}, func() error { got[no] = n; return nil }); err != nil {
		t.Fatal(err)
	}
	return got
}

// allPages is what saved returns after a complete crawl.
func (s *shop) allPages() map[string]int {
	want := map[string]int{}
	for _, p := range s.Products() {
		want[p.No] = 1 + (len(p.Reviews)+4)/5 // 5 reviews to a page
	}
	return want
}

func (s *shop) count(t *testing.T, status string) int {
	t.Helper()
	counts, err := s.db.CountURLs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return counts[status]
}

func TestCrawlSavesTheWholeShop(t *testing.T) {
	s := newShop(t, 60, 300, fakesite.Faults{})
	s.run(t)
	if got, want := s.saved(t), s.allPages(); !maps.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
	if n := s.count(t, "skipped"); n != 1 {
		t.Errorf("skipped %d URLs, want only the dead link", n)
	}
	for u, n := range s.hits {
		if n != 1 {
			t.Errorf("fetched %s %d times", u, n)
		}
	}
}

func TestCrawlStopsAtTheLimit(t *testing.T) {
	s := newShop(t, 100, 30, fakesite.Faults{})
	s.run(t)
	got, all := s.saved(t), s.allPages()
	if len(got) != 30 {
		t.Errorf("saved %d products, want exactly 30", len(got))
	}
	for no, n := range got {
		if n != all[no] {
			t.Errorf("%s: saved %d pages, want %d", no, n, all[no])
		}
	}
	if n := s.count(t, "working"); n != 0 {
		t.Errorf("%d URLs are still being worked on", n)
	}
}

func TestCrawlSurvivesFailures(t *testing.T) {
	s := newShop(t, 60, 300, fakesite.Faults{ErrorRate: 0.1, LimitEvery: 40, BlockAfter: 70, BlockCount: 1})
	s.skipWaiting(t)
	s.run(t)
	if got, want := s.saved(t), s.allPages(); !maps.Equal(got, want) {
		t.Errorf("results differ from a clean crawl: got %v\nwant %v", got, want)
	}
}

func TestStoppedCrawlCanBeResumed(t *testing.T) {
	s := newShop(t, 60, 300, fakesite.Faults{})
	stopping, stop := context.WithCancel(ctx)
	time.AfterFunc(300*time.Millisecond, stop)
	if err := s.crawler.Run(stopping); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled (did it finish before it was stopped?)", err)
	}
	if n := s.count(t, "working"); n != 0 {
		t.Errorf("%d URLs were not given back", n)
	}

	s.run(t)
	if got, want := s.saved(t), s.allPages(); !maps.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
	for u, n := range s.hits {
		if n != 1 && u != "/robots.txt" {
			t.Errorf("fetched %s %d times", u, n)
		}
	}
}

func TestTwoCrawlersShareTheWork(t *testing.T) {
	s := newShop(t, 60, 40, fakesite.Faults{})
	second := *s.crawler
	second.Queue = queue.New(s.db.Pool(), 40)
	done := make(chan error)
	go func() { done <- second.Run(ctx) }()
	s.run(t)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := len(s.saved(t)); got != 40 {
		t.Errorf("saved %d products, want exactly 40", got)
	}
}

func TestBlockingSiteStopsTheCrawl(t *testing.T) {
	s := newShop(t, 60, 300, fakesite.Faults{BlockAfter: 20, BlockCount: 1000})
	s.skipWaiting(t)
	limited, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.crawler.Run(limited); !errors.Is(err, queue.ErrBlocked) {
		t.Fatalf("got %v, want ErrBlocked", err)
	}
	if n := s.count(t, "failed"); n != 0 {
		t.Errorf("%d URLs failed, but the site is to blame, not them", n)
	}
}

// refusing answers every request the way Adidas does now.
type refusing struct{ requests int }

func (r *refusing) Fetch(context.Context, string) (fetch.Page, error) {
	r.requests++
	return fetch.Page{}, fetch.ErrBlocked
}

func TestNoCrawlWithoutRobots(t *testing.T) {
	s := newShop(t, 10, 300, fakesite.Faults{})
	f := &refusing{}
	s.crawler.Fetcher = f
	if err := s.crawler.Run(ctx); !errors.Is(err, fetch.ErrNoRobots) || f.requests != 1 {
		t.Errorf("got %v after %d requests, want ErrNoRobots after 1", err, f.requests)
	}
}

func TestDifferentSitesCannotBeMixed(t *testing.T) {
	s := newShop(t, 10, 300, fakesite.Faults{})
	if err := s.crawler.Queue.SetInterval(ctx, "www.adidas.jp", time.Second); err != nil {
		t.Fatal(err)
	}
	if err := s.crawler.Run(ctx); err == nil {
		t.Error("the fake shop was crawled into a database with another site")
	}
}
