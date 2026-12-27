package config

import (
	"testing"

	"adidas-crawler/internal/queue"
)

func TestLink(t *testing.T) {
	for _, tc := range []struct {
		seed, url string
		want      queue.Link // empty if the URL is not part of the crawl
	}{
		{"https://www.adidas.jp/men", "https://WWW.adidas.jp/men/?utm_source=x&start=48#top",
			queue.Link{URL: "https://www.adidas.jp/men?start=48", Host: "www.adidas.jp", Kind: queue.Listing}},
		{"https://www.adidas.jp/men", "https://www.adidas.jp/-/HB9386.html?color=black",
			queue.Link{URL: "https://www.adidas.jp/-/HB9386.html", Host: "www.adidas.jp", Kind: queue.Product, ProductNo: "HB9386"}},
		{"https://shop.adidas.jp/men/", "https://shop.adidas.jp/products/HB9386/",
			queue.Link{URL: "https://shop.adidas.jp/products/HB9386", Host: "shop.adidas.jp", Kind: queue.Product, ProductNo: "HB9386"}},
		{"https://www.adidas.jp/men", "https://www.adidas.jp/メンズ-tシャツ?start=48",
			queue.Link{URL: "https://www.adidas.jp/%E3%83%A1%E3%83%B3%E3%82%BA-t%E3%82%B7%E3%83%A3%E3%83%84?start=48", Host: "www.adidas.jp", Kind: queue.Listing}},
		{"https://www.adidas.jp/men", "https://www.adidas.jp/レディース-tシャツ", queue.Link{}},
		{"https://www.adidas.jp/men", "https://www.adidas.jp/women", queue.Link{}},
		{"https://www.adidas.jp/men", "https://www.adidas.jp/mental-health", queue.Link{}},
		{"https://www.adidas.jp/men", "https://example.com/men", queue.Link{}},
		{"https://www.adidas.jp/men", "mailto:help@adidas.jp", queue.Link{}},
		{"http://localhost:8080/men", "http://localhost:8080/men?page=2",
			queue.Link{URL: "http://localhost:8080/men?page=2", Host: "localhost:8080", Kind: queue.Listing}},
		{"http://localhost:8080/men", "http://localhost:8080/reviews/A0001?page=2",
			queue.Link{URL: "http://localhost:8080/reviews/A0001?page=2", Host: "localhost:8080", Kind: queue.Reviews, ProductNo: "A0001"}},
		{"http://localhost:8080/men", "http://localhost:9999/men", queue.Link{}},
	} {
		rules, err := RulesFor(tc.seed)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := rules.Link(tc.url)
		if got != tc.want || ok != (tc.want != queue.Link{}) {
			t.Errorf("%s: got %+v %v, want %+v", tc.url, got, ok, tc.want)
		}
	}
	if _, err := RulesFor("https://example.com/men"); err == nil {
		t.Error("an unknown site should be an error")
	}
}
