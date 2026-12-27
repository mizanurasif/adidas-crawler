package fetch

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var ctx = context.Background()

// serve starts a server and returns its address and a fetcher allowed to use it.
func serve(t *testing.T, h http.HandlerFunc) (string, *HTTP) {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	return server.URL, NewHTTP(strings.TrimPrefix(server.URL, "http://"))
}

func TestFetchReturnsThePage(t *testing.T) {
	var agent string
	address, f := serve(t, func(w http.ResponseWriter, r *http.Request) {
		agent = r.UserAgent()
		if r.URL.Path == "/old" {
			http.Redirect(w, r, "/new", http.StatusMovedPermanently)
			return
		}
		w.Write([]byte("ロングスリーブTシャツ"))
	})
	page, err := f.Fetch(ctx, address+"/old")
	if err != nil {
		t.Fatal(err)
	}
	if string(page.Body) != "ロングスリーブTシャツ" || page.StatusCode != 200 || page.FinalURL != address+"/new" {
		t.Errorf("got %d %s %q", page.StatusCode, page.FinalURL, page.Body)
	}
	if agent != userAgent {
		t.Errorf("sent user agent %q, want %q", agent, userAgent)
	}
}

func TestStatusDecidesTheError(t *testing.T) {
	all := []error{ErrNotFound, ErrUnusable, ErrBlocked}
	for code, want := range map[int]error{
		404: ErrNotFound, 410: ErrNotFound, 403: ErrBlocked, 400: ErrUnusable, 451: ErrUnusable,
		408: nil, 500: nil, 503: nil, // nil: none of these errors, so it is tried again
	} {
		address, f := serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
		_, err := f.Fetch(ctx, address)
		if err == nil {
			t.Errorf("status %d: got no error", code)
		}
		for _, e := range all {
			if errors.Is(err, e) != (e == want) {
				t.Errorf("status %d: got %v, want %v", code, err, want)
			}
		}
	}
}

func TestRateLimitSaysHowLongToWait(t *testing.T) {
	for header, want := range map[string]time.Duration{
		"120": 2 * time.Minute, "": 0, "soon": 0, "-5": 0,
		time.Now().Add(time.Hour).UTC().Format(http.TimeFormat):  time.Hour,
		time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat): 0,
	} {
		address, f := serve(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", header)
			w.WriteHeader(http.StatusTooManyRequests)
		})
		_, err := f.Fetch(ctx, address)
		var limit *RateLimitError
		if !errors.As(err, &limit) {
			t.Fatalf("%q: got %v, want a RateLimitError", header, err)
		}
		if diff := (limit.RetryAfter - want).Abs(); diff > 5*time.Second {
			t.Errorf("%q: got %s, want about %s", header, limit.RetryAfter, want)
		}
	}
}

func TestBlockPageWithStatus200IsABlock(t *testing.T) {
	address, f := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("<h1>Unfortunately we are unable to give you access to our site at this time.</h1>"))
	})
	if _, err := f.Fetch(ctx, address); !errors.Is(err, ErrBlocked) {
		t.Errorf("got %v, want ErrBlocked", err)
	}
}

func TestPagesThatCanNeverWorkAreUnusable(t *testing.T) {
	other, _ := serve(t, func(http.ResponseWriter, *http.Request) {
		t.Error("the crawler visited a site that isn't allowed")
	})
	address, f := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			w.Write(bytes.Repeat([]byte("x"), maxBodySize+1))
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/away":
			http.Redirect(w, r, other, http.StatusFound)
		}
	})
	for _, path := range []string{"/big", "/loop", "/away"} {
		if _, err := f.Fetch(ctx, address+path); !errors.Is(err, ErrUnusable) {
			t.Errorf("%s: got %v, want ErrUnusable", path, err)
		}
	}
}

func TestSlowPageTimesOut(t *testing.T) {
	address, f := serve(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	f.client.Timeout = 50 * time.Millisecond
	_, err := f.Fetch(ctx, address)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, want a timeout", err)
	}

	// Shutting down must not look like a timeout.
	f.client.Timeout = requestTimeout
	stopping, stop := context.WithCancel(ctx)
	time.AfterFunc(50*time.Millisecond, stop)
	if _, err := f.Fetch(stopping, address); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want context.Canceled", err)
	}
}
