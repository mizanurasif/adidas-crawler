package queue

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

func TestCapHoldsWithManyWorkers(t *testing.T) {
	q := newQueue(t)
	q.maxProducts = 300
	var links []Link
	for i := range 400 {
		links = append(links, product(fmt.Sprint(i)))
	}
	add(t, q, links...)

	var claimed atomic.Int64
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			for {
				_, err := q.Claim(ctx)
				if errors.Is(err, ErrNoJob) {
					return
				}
				if err != nil {
					t.Error(err)
					return
				}
				claimed.Add(1)
			}
		})
	}
	wg.Wait()
	if claimed.Load() != 300 {
		t.Errorf("claimed %d products, want exactly 300", claimed.Load())
	}
}

func TestFullCapStillAllowsReviews(t *testing.T) {
	q := newQueue(t)
	q.maxProducts = 1
	add(t, q, product("A"))
	a := claim(t, q)

	add(t, q, product("B"),
		Link{URL: "https://shop/men", Host: "shop", Kind: Listing},
		Link{URL: "https://reviews/A", Host: "reviews", Kind: Reviews, ProductNo: "A"})
	if got := claim(t, q); got.Kind != Reviews {
		t.Errorf("got %s, want reviews", got.Kind)
	}
	if j, err := q.Claim(ctx); !errors.Is(err, ErrNoJob) {
		t.Errorf("got %s %v, want nothing while the cap is full", j.URL, err)
	}

	// A saved product keeps its slot.
	if err := q.Done(ctx, a, nil, nil); err != nil {
		t.Fatal(err)
	}
	if j, err := q.Claim(ctx); !errors.Is(err, ErrNoJob) {
		t.Errorf("got %s %v, want nothing after the only slot was used", j.URL, err)
	}
}

func TestSlotIsReturnedOnlyWhenProductIsGivenUp(t *testing.T) {
	q := newQueue(t)
	q.maxProducts = 1
	add(t, q, product("A"))
	a := claim(t, q)
	add(t, q, product("B"))

	// A product waiting for a retry still holds its slot.
	if err := q.Retry(ctx, a, errors.New("timeout")); err != nil {
		t.Fatal(err)
	}
	if j, err := q.Claim(ctx); !errors.Is(err, ErrNoJob) {
		t.Fatalf("got %s %v, want nothing while A waits", j.URL, err)
	}
	retryNow(t, q)
	a = claim(t, q)
	if a.ProductNo != "A" {
		t.Fatalf("got %s, want A again", a.ProductNo)
	}

	if err := q.Skip(ctx, a, "404"); err != nil {
		t.Fatal(err)
	}
	if b := claim(t, q); b.ProductNo != "B" {
		t.Errorf("got %s, want B to use the free slot", b.ProductNo)
	}
}
