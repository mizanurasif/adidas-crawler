// Package fakesite is the fake shop, shared by cmd/fakesite and the tests.
//
// Its products are invented and its HTML is our own. It shows that the crawler
// works, not that the parsers match the real Adidas pages.
package fakesite

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
)

const (
	productsPerPage = 24
	reviewsPerPage  = 5

	// goneNo is a product that the first listing links to but that no longer
	// exists, as happens in real shops.
	goneNo = "GONE1"
)

//go:embed pages.html
var pagesHTML string

var pages = template.Must(template.New("").Funcs(template.FuncMap{"yen": yen}).Parse(pagesHTML))

// Site serves the fake shop. Create it with New.
type Site struct {
	products []Product
	byNo     map[string]Product
	faults   faults
}

// New returns a shop with this many products. The same number always gives the
// same products, so two crawls can be compared.
func New(products int, f Faults) *Site {
	s := &Site{byNo: map[string]Product{}, faults: faults{Faults: f}}
	for i := range products {
		p := newProduct(i)
		s.products = append(s.products, p)
		s.byNo[p.No] = p
	}
	return s
}

// Products returns the data behind the pages, for checking a crawl's results.
func (s *Site) Products() []Product {
	return s.products
}

// Handler returns the shop's web pages, including its simulated failures.
func (s *Site) Handler() http.Handler {
	shop := http.NewServeMux()
	shop.HandleFunc("GET /men", s.listing)
	shop.HandleFunc("GET /products/{no}", s.product)
	shop.HandleFunc("GET /reviews/{no}", s.reviews)

	all := http.NewServeMux()
	all.Handle("/", s.faults.wrap(shop))
	all.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "User-agent: *\nDisallow: /cart\n")
	})
	return all
}

func (s *Site) listing(w http.ResponseWriter, r *http.Request) {
	products, next, ok := page(s.products, productsPerPage, r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	gone := ""
	if n := r.FormValue("page"); n == "" || n == "1" {
		gone = goneNo
	}
	render(w, "listing", map[string]any{"Products": products, "Next": next, "Gone": gone})
}

func (s *Site) product(w http.ResponseWriter, r *http.Request) {
	p, ok := s.byNo[r.PathValue("no")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	render(w, "product", p)
}

func (s *Site) reviews(w http.ResponseWriter, r *http.Request) {
	p, ok := s.byNo[r.PathValue("no")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	reviews, next, ok := page(p.Reviews, reviewsPerPage, r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	render(w, "reviews", map[string]any{"Product": p, "Reviews": reviews, "Next": next})
}

// page returns the items for the request's ?page= number, which starts at 1,
// and the number of the next page, or 0 on the last one.
func page[T any](items []T, size int, r *http.Request) (part []T, next int, ok bool) {
	n := 1
	if v := r.FormValue("page"); v != "" {
		var err error
		if n, err = strconv.Atoi(v); err != nil || n < 1 {
			return nil, 0, false
		}
	}
	start := (n - 1) * size
	if start >= len(items) && n > 1 {
		return nil, 0, false
	}
	end := min(start+size, len(items))
	if end < len(items) {
		next = n + 1
	}
	return items[start:end], next, true
}

func render(w http.ResponseWriter, name string, data any) {
	// Render to memory first, so a template error can't send half a page.
	var body bytes.Buffer
	if err := pages.ExecuteTemplate(&body, name, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	body.WriteTo(w)
}
