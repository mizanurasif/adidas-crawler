package fetch

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestRobotsRules(t *testing.T) {
	address, f := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/robots.txt" {
			t.Errorf("fetched %s", r.URL.Path)
		}
		w.Write([]byte("User-agent: badbot\nDisallow: /\n\n" +
			"User-agent: *\nCrawl-delay: 3\nDisallow: /cart\nDisallow: /*?sort=\nAllow: /cart/help\n"))
	})
	robots, err := LoadRobots(ctx, f, address+"/men?page=2")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		"/men": true, "/men?page=2": true, "/cart": false, "/cart/1": false,
		"/cart/help": true, "/men?sort=price": false,
	} {
		if got := robots.Allowed(address + path); got != want {
			t.Errorf("%s: allowed=%v, want %v", path, got, want)
		}
	}
	if robots.CrawlDelay() != 3*time.Second {
		t.Errorf("got crawl delay %s, want 3s", robots.CrawlDelay())
	}
}

func TestSiteWithoutRobotsAllowsEverything(t *testing.T) {
	address, f := serve(t, http.NotFound)
	robots, err := LoadRobots(ctx, f, address)
	if err != nil {
		t.Fatal(err)
	}
	if !robots.Allowed(address+"/men") || robots.CrawlDelay() != 0 {
		t.Error("want everything allowed with no delay")
	}
}

func TestUnreadableRobotsIsAnError(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"blocked":      func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) },
		"server error": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) },
		"web page":     func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("\n<!DOCTYPE html><h1>Hello</h1>")) },
	} {
		address, f := serve(t, handler)
		if _, err := LoadRobots(ctx, f, address); !errors.Is(err, ErrNoRobots) {
			t.Errorf("%s: got %v, want ErrNoRobots", name, err)
		}
	}
}
