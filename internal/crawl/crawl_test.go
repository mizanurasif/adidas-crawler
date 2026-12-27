package crawl

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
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

// checkData compares the product tables with the fake shop's own data. It checks
// want products, because a crawl with a limit doesn't save all of them.
// The parser tests already compare every field, so here we check a few fields
// and that no rows are missing or saved twice.
func (s *shop) checkData(t *testing.T, want int) {
	t.Helper()
	rows, err := s.db.Pool().Query(ctx, `
		SELECT product_no, concat_ws('|', name, price_yen, coalesce(review_count, 0),
			(SELECT count(*) FROM reviews r WHERE r.product_no = p.product_no),
			(SELECT count(*) FROM size_measurements m WHERE m.product_no = p.product_no),
			(SELECT count(*) FROM coordinated_products c WHERE c.product_no = p.product_no),
			(SELECT count(*) FROM special_functions f WHERE f.product_no = p.product_no))
		FROM products p`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	var no, data string
	if _, err := pgx.ForEachRow(rows, []any{&no, &data}, func() error { got[no] = data; return nil }); err != nil {
		t.Fatal(err)
	}

	if len(got) != want {
		t.Errorf("got %d products in the table, want %d", len(got), want)
	}
	for _, p := range s.Products() {
		data, ok := got[p.No]
		if !ok {
			continue
		}
		wantData := fmt.Sprintf("%s|%d|%d|%d|%d|%d|%d", p.Name, p.PriceYen, len(p.Reviews), len(p.Reviews),
			len(p.Chart)*len(p.ChartSizes()), len(p.Coordinated), len(p.Functions))
		if data != wantData {
			t.Errorf("%s:\n got %s\nwant %s", p.No, data, wantData)
		}
	}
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
	s.checkData(t, 60)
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
	s.checkData(t, 30)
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
	s.checkData(t, 60)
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
	s.checkData(t, 60)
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
	s.checkData(t, 40)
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

// Disabled together with the robots.txt check in crawl.go.
//
// // refusing answers every request the way Adidas does now.
// type refusing struct{ requests int }
//
// func (r *refusing) Fetch(context.Context, string) (fetch.Page, error) {
// 	r.requests++
// 	return fetch.Page{}, fetch.ErrBlocked
// }
//
// func TestNoCrawlWithoutRobots(t *testing.T) {
// 	s := newShop(t, 10, 300, fakesite.Faults{})
// 	f := &refusing{}
// 	s.crawler.Fetcher = f
// 	if err := s.crawler.Run(ctx); !errors.Is(err, fetch.ErrNoRobots) || f.requests != 1 {
// 		t.Errorf("got %v after %d requests, want ErrNoRobots after 1", err, f.requests)
// 	}
// }

func TestDifferentSitesCannotBeMixed(t *testing.T) {
	s := newShop(t, 10, 300, fakesite.Faults{})
	if err := s.crawler.Queue.SetInterval(ctx, "www.adidas.jp", time.Second); err != nil {
		t.Fatal(err)
	}
	if err := s.crawler.Run(ctx); err == nil {
		t.Error("the fake shop was crawled into a database with another site")
	}
}

// redesigned is a site where one product page has a new design, so our
// selectors find nothing on it.
type redesigned struct {
	fetch.Fetcher
	broken string // product number
}

func (r *redesigned) Fetch(ctx context.Context, url string) (fetch.Page, error) {
	page, err := r.Fetcher.Fetch(ctx, url)
	if strings.HasSuffix(url, "/products/"+r.broken) {
		page.Body = []byte("<h2>" + r.broken + "</h2>")
	}
	return page, err
}

func TestPageWeCannotReadIsFailedButKept(t *testing.T) {
	s := newShop(t, 10, 300, fakesite.Faults{})
	s.crawler.Fetcher = &redesigned{Fetcher: s.crawler.Fetcher, broken: "A0003"}
	s.run(t)
	s.checkData(t, 9) // the other products are not affected

	var status string
	var hasPage bool
	err := s.db.Pool().QueryRow(ctx, `
		SELECT status, EXISTS (SELECT FROM pages WHERE url_id = id)
		FROM urls WHERE product_no = 'A0003' AND kind = 'product'`).Scan(&status, &hasPage)
	if err != nil {
		t.Fatal(err)
	}
	if status != "failed" || !hasPage {
		t.Errorf("got status %s, page kept: %v, want failed and true", status, hasPage)
	}
}
