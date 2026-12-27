package config

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"adidas-crawler/internal/queue"
)

// Rules decide which URLs of a website belong to the crawl, and what kind of
// page each one is. Supporting another website starts with adding its rules.
type Rules struct {
	Hosts []string // the site's addresses, including the port if there is one

	listing, product, reviews *regexp.Regexp // matched to the path; nil matches nothing

	// pageParams are the query parameters that choose a page of a list. All
	// others, such as tracking and sorting, are removed, because they would
	// make the same page look like many different ones.
	pageParams []string
}

// adidasRules are based on the redirects we saw: the site refused our requests,
// so check them against real pages before the first crawl.
var adidasRules = Rules{
	Hosts:      []string{"www.adidas.jp", "shop.adidas.jp"},
	listing:    regexp.MustCompile(`^/men(?:[-_/].*)?$`),
	product:    regexp.MustCompile(`^/[^/]+/([A-Z0-9]{6})(?:\.html)?$`), // /-/HB9386.html
	pageParams: []string{"start"},
}

// fakeRules match internal/fakesite. Hosts is filled in by RulesFor.
var fakeRules = Rules{
	listing:    regexp.MustCompile(`^/men$`),
	product:    regexp.MustCompile(`^/products/(\w+)$`),
	reviews:    regexp.MustCompile(`^/reviews/(\w+)$`),
	pageParams: []string{"page"},
}

// RulesFor returns the rules of the website that the seed URL belongs to. An
// address on this computer is taken to be the fake shop.
func RulesFor(seedURL string) (Rules, error) {
	u, err := url.Parse(seedURL)
	if err != nil {
		return Rules{}, fmt.Errorf("seed URL: %w", err)
	}
	host := strings.ToLower(u.Host)
	if slices.Contains(adidasRules.Hosts, host) {
		return adidasRules, nil
	}
	if name := u.Hostname(); name == "localhost" || net.ParseIP(name).IsLoopback() {
		rules := fakeRules
		rules.Hosts = []string{host}
		return rules, nil
	}
	return Rules{}, fmt.Errorf("there are no URL rules for %s", u.Host)
}

// Link cleans up a full URL and works out what it leads to. It returns false if
// the URL is not part of the crawl. Different spellings of the same address
// give the same result, so each page is queued only once.
func (r Rules) Link(rawURL string) (queue.Link, bool) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return queue.Link{}, false
	}
	host := strings.ToLower(u.Host)
	if !slices.Contains(r.Hosts, host) {
		return queue.Link{}, false
	}
	path := strings.TrimRight(u.Path, "/")

	link := queue.Link{Host: host}
	query := url.Values{}
	if m := match(r.product, path); m != nil {
		link.Kind, link.ProductNo = queue.Product, m[1]
	} else if m := match(r.reviews, path); m != nil {
		link.Kind, link.ProductNo = queue.Reviews, m[1]
	} else if match(r.listing, path) != nil {
		link.Kind = queue.Listing
	} else {
		return queue.Link{}, false
	}
	if link.Kind != queue.Product {
		for _, name := range r.pageParams {
			if v := u.Query().Get(name); v != "" {
				query.Set(name, v)
			}
		}
	}

	clean := url.URL{Scheme: u.Scheme, Host: host, Path: path, RawQuery: query.Encode()}
	link.URL = clean.String()
	return link, true
}

func match(pattern *regexp.Regexp, path string) []string {
	if pattern == nil {
		return nil
	}
	return pattern.FindStringSubmatch(path)
}
