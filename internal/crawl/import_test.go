package crawl

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"adidas-crawler/internal/fakesite"
	"adidas-crawler/internal/queue"
)

func TestImportSavedPages(t *testing.T) {
	s := newShop(t, 3, 2, fakesite.Faults{})
	dir := t.TempDir()
	save := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name+".html"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range s.Products()[:2] {
		page := httptest.NewRecorder()
		s.Handler().ServeHTTP(page, httptest.NewRequest("GET", "/products/"+p.No, nil))
		address := strings.TrimSuffix(s.crawler.Config.SeedURL, "/men") + "/products/" + p.No
		save(p.No, `<link rel="canonical" href="`+address+`">`+page.Body.String())
	}
	save("BLOCKED", "<h1>Unfortunately we are unable to give you access</h1>")

	// The second time must give the same result.
	for range 2 {
		n, err := Import(ctx, s.crawler.Queue, s.crawler.Rules, dir)
		if n != 2 || err == nil || !strings.Contains(err.Error(), "BLOCKED") {
			t.Fatalf("got %d pages and error %v, want 2 and an error about BLOCKED", n, err)
		}
		if done := s.count(t, "done"); done != 2 {
			t.Errorf("%d URLs are done, want 2", done)
		}
	}

	// Both slots are taken now, so there is no work left for a crawl.
	if err := s.crawler.Queue.Add(ctx, queue.Link{URL: "http://x/3", Host: "x", Kind: queue.Product, ProductNo: "A0002"}); err != nil {
		t.Fatal(err)
	}
	if more, err := s.crawler.Queue.HasWork(ctx); more || err != nil {
		t.Errorf("got more work %v %v, but imported products must count towards the limit", more, err)
	}
}
