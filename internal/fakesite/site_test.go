package fakesite

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

func serve(t *testing.T, products int, f Faults) (*Site, *httptest.Server) {
	t.Helper()
	s := New(products, f)
	server := httptest.NewServer(s.Handler())
	t.Cleanup(server.Close)
	return s, server
}

func get(t *testing.T, server *httptest.Server, path string) (int, string) {
	t.Helper()
	res, err := http.Get(server.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, html.UnescapeString(string(body))
}

var (
	productLink = regexp.MustCompile(`href="/products/(\w+)"`)
	nextLink    = regexp.MustCompile(`class="next" href="([^"]+)"`)
)

// follow visits path and every "next" page after it.
func follow(t *testing.T, server *httptest.Server, path string) (bodies []string) {
	t.Helper()
	for path != "" {
		status, body := get(t, server, path)
		if status != http.StatusOK {
			t.Fatalf("%s: got status %d", path, status)
		}
		bodies = append(bodies, body)
		path = ""
		if m := nextLink.FindStringSubmatch(body); m != nil {
			path = m[1]
		}
	}
	return bodies
}

func TestEveryProductCanBeReachedFromTheSeed(t *testing.T) {
	s, server := serve(t, 100, Faults{})
	found := map[string]bool{}
	for _, body := range follow(t, server, "/men") {
		for _, m := range productLink.FindAllStringSubmatch(body, -1) {
			found[m[1]] = true
		}
	}
	for _, p := range s.Products() {
		if !found[p.No] {
			t.Errorf("no listing links to %s", p.No)
		}
	}
	if status, _ := get(t, server, "/products/"+goneNo); !found[goneNo] || status != http.StatusNotFound {
		t.Errorf("dead link: listed=%v status=%d, want true and 404", found[goneNo], status)
	}
}

func TestPagesShowTheProductData(t *testing.T) {
	s, server := serve(t, 20, Faults{})
	for _, p := range s.Products() {
		_, body := get(t, server, "/products/"+p.No)
		want := append([]string{p.No, p.Name, p.Category, p.Description, yen(p.PriceYen)}, p.Keywords...)
		for _, row := range p.Chart {
			want = append(append(want, row.Name), row.Values...)
			if len(row.Values) != len(p.ChartSizes()) {
				t.Errorf("%s: %d values for %d sizes", p.No, len(row.Values), len(p.ChartSizes()))
			}
		}
		for _, f := range p.Functions {
			want = append(want, f.Name)
		}
		for _, c := range p.Coordinated {
			want = append(want, c.No, c.Name)
		}
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: page does not show %q", p.No, w)
			}
		}
		if len(p.Reviews) > 0 {
			reviews := strings.Join(follow(t, server, "/reviews/"+p.No), "")
			if got := strings.Count(reviews, "data-review-id="); got != len(p.Reviews) {
				t.Errorf("%s: got %d reviews, want %d", p.No, got, len(p.Reviews))
			}
		}
	}
}

func TestProductsCoverTheAwkwardCases(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range New(60, Faults{}).Products() {
		seen["no size chart"] = seen["no size chart"] || len(p.Chart) == 0
		seen["extra measurements"] = seen["extra measurements"] || len(p.Chart) > 2
		seen["no reviews"] = seen["no reviews"] || len(p.Reviews) == 0
		seen["several review pages"] = seen["several review pages"] || len(p.Reviews) > 2*reviewsPerPage
		seen["no functions"] = seen["no functions"] || len(p.Functions) == 0
		seen["two functions"] = seen["two functions"] || len(p.Functions) == 2
		seen["no coordinated"] = seen["no coordinated"] || len(p.Coordinated) == 0
		seen["two coordinated"] = seen["two coordinated"] || len(p.Coordinated) == 2
		seen["sale"] = seen["sale"] || p.Sale
	}
	for name, ok := range seen {
		if !ok {
			t.Errorf("no product has: %s", name)
		}
	}
}

func TestFaults(t *testing.T) {
	statuses := func(f Faults, n int) (got []int) {
		_, server := serve(t, 1, f)
		for range n {
			status, _ := get(t, server, "/men")
			got = append(got, status)
		}
		return got
	}
	for name, tc := range map[string]struct {
		faults Faults
		want   []int
	}{
		"none":   {Faults{}, []int{200, 200, 200}},
		"errors": {Faults{ErrorRate: 1}, []int{500, 500, 500}},
		"limit":  {Faults{LimitEvery: 2}, []int{200, 429, 200, 429}},
		"block":  {Faults{BlockAfter: 1, BlockCount: 2}, []int{200, 403, 403, 200}},
	} {
		got := statuses(tc.faults, len(tc.want))
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: got %v, want %v", name, got, tc.want)
				break
			}
		}
	}

	_, server := serve(t, 1, Faults{SlowRate: 1, SlowBy: 200 * time.Millisecond})
	start := time.Now()
	if status, _ := get(t, server, "/men"); status != 200 || time.Since(start) < 200*time.Millisecond {
		t.Errorf("slow: got status %d after %s", status, time.Since(start))
	}
}
