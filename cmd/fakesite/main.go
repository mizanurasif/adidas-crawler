// Command fakesite serves a local fake shop for demos.
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"adidas-crawler/internal/fakesite"
)

func main() {
	addr := flag.String("addr", "localhost:8080", "address to listen on")
	products := flag.Int("products", 400, "number of products")
	var f fakesite.Faults
	flag.Float64Var(&f.ErrorRate, "errors", 0, "share of requests that get a 500, from 0 to 1")
	flag.Float64Var(&f.SlowRate, "slow", 0, "share of requests that are slow, from 0 to 1")
	flag.DurationVar(&f.SlowBy, "slow-by", 40*time.Second, "how late slow requests are answered")
	flag.Int64Var(&f.LimitEvery, "limit-every", 0, "answer every Nth request with a 429 (0 = never)")
	flag.Int64Var(&f.BlockAfter, "block-after", 0, "number of requests before the block starts")
	flag.Int64Var(&f.BlockCount, "block-count", 0, "number of requests that get a 403 (0 = never)")
	flag.Parse()

	server := &http.Server{
		Addr:              *addr,
		Handler:           fakesite.New(*products, f).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("fake shop with %d products: http://%s/men", *products, *addr)
	log.Fatal(server.ListenAndServe())
}
