package fakesite

import (
	"math/rand/v2"
	"net/http"
	"sync/atomic"
	"time"
)

// Faults are the failures to simulate. The zero value has none.
type Faults struct {
	ErrorRate float64       // share of requests that get a 500, from 0 to 1
	SlowRate  float64       // share of requests that are answered late, from 0 to 1
	SlowBy    time.Duration // how late

	LimitEvery int64 // every Nth request gets a 429 that asks for a 1 second wait

	// After BlockAfter requests, the next BlockCount get a 403. Then the shop
	// works again, as if the block had been lifted.
	BlockAfter, BlockCount int64
}

type faults struct {
	Faults
	requests atomic.Int64
}

// wrap returns a handler that fails some requests and passes the rest to next.
func (f *faults) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := f.requests.Add(1)
		switch {
		case f.BlockCount > 0 && n > f.BlockAfter && n <= f.BlockAfter+f.BlockCount:
			http.Error(w, "Unfortunately we are unable to give you access to our site at this time.", http.StatusForbidden)
			return
		case f.LimitEvery > 0 && n%f.LimitEvery == 0:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		case rand.Float64() < f.ErrorRate:
			http.Error(w, "simulated error", http.StatusInternalServerError)
			return
		case rand.Float64() < f.SlowRate:
			select {
			case <-r.Context().Done(): // the crawler gave up waiting
				return
			case <-time.After(f.SlowBy):
			}
		}
		next.ServeHTTP(w, r)
	})
}
