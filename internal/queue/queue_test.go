package queue

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"adidas-crawler/internal/store"
)

var ctx = context.Background()

// newQueue returns a queue in its own empty schema, dropped after the test, so
// real crawl data is never touched.
func newQueue(t *testing.T) *Queue {
	t.Helper()
	address := os.Getenv("TEST_DATABASE_URL")
	if address == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	conn, err := pgx.Connect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("test_queue_%d", time.Now().UnixNano())
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := conn.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
		conn.Close(ctx)
	})

	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	db, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return New(db.Pool(), 1000)
}

func product(no string) Link {
	return Link{URL: "https://shop/" + no, Host: "shop", Kind: Product, ProductNo: no}
}

func add(t *testing.T, q *Queue, links ...Link) {
	t.Helper()
	if err := q.Add(ctx, links...); err != nil {
		t.Fatal(err)
	}
}

func claim(t *testing.T, q *Queue) Job {
	t.Helper()
	j, err := q.Claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// expireLeases makes every lease look old, as if the workers had crashed.
func expireLeases(t *testing.T, q *Queue) {
	t.Helper()
	if _, err := q.pool.Exec(ctx,
		"UPDATE urls SET lease_until = now() - interval '1 second' WHERE status = 'working'"); err != nil {
		t.Fatal(err)
	}
}

func TestWorkersNeverShareAURL(t *testing.T) {
	q := newQueue(t)
	const urls = 200
	for i := range urls {
		add(t, q, product(fmt.Sprint(i)))
	}

	var mu sync.Mutex
	claims := map[string]int{}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			for {
				j, err := q.Claim(ctx)
				if errors.Is(err, ErrNoJob) {
					return
				}
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				claims[j.URL]++
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if len(claims) != urls {
		t.Errorf("claimed %d different URLs, want %d", len(claims), urls)
	}
	for u, n := range claims {
		if n != 1 {
			t.Errorf("%s was claimed %d times", u, n)
		}
	}
}

func TestCrashedWorkerIsReplaced(t *testing.T) {
	q := newQueue(t)
	add(t, q, product("A"))
	slow := claim(t, q)
	if _, err := q.Claim(ctx); !errors.Is(err, ErrNoJob) {
		t.Fatalf("URL was offered while still held: %v", err)
	}

	expireLeases(t, q)
	fresh := claim(t, q)
	if fresh.ID != slow.ID || fresh.Attempts != 2 {
		t.Errorf("got URL %d attempt %d, want URL %d attempt 2", fresh.ID, fresh.Attempts, slow.ID)
	}

	// The first worker wakes up late. Nothing it does may count.
	saved := false
	err := q.Done(ctx, slow, nil, func(pgx.Tx) error { saved = true; return nil })
	if !errors.Is(err, ErrLeaseLost) || saved {
		t.Errorf("late Done: err=%v saved=%v, want ErrLeaseLost and false", err, saved)
	}
	if err := q.Extend(ctx, slow); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("late Extend: got %v, want ErrLeaseLost", err)
	}
	if err := q.Done(ctx, fresh, nil, nil); err != nil {
		t.Errorf("current worker could not finish: %v", err)
	}
}

func TestExtendKeepsTheURL(t *testing.T) {
	q := newQueue(t)
	add(t, q, product("A"))
	j := claim(t, q)
	expireLeases(t, q)
	if err := q.Extend(ctx, j); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Claim(ctx); !errors.Is(err, ErrNoJob) {
		t.Errorf("extended URL was offered again: %v", err)
	}
}

func TestDoneQueuesLinksOnceAndInPriorityOrder(t *testing.T) {
	q := newQueue(t)
	page1 := Link{URL: "https://shop/men", Host: "shop", Kind: Listing}
	page2 := Link{URL: "https://shop/men?page=2", Host: "shop", Kind: Listing}
	reviews := Link{URL: "https://reviews/A", Host: "reviews", Kind: Reviews, ProductNo: "A"}
	sameProduct := product("A")
	sameProduct.URL += "?color=black"

	add(t, q, page1)
	found := []Link{page2, page1, product("A"), product("A"), sameProduct, reviews}
	if err := q.Done(ctx, claim(t, q), found, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []Kind{Reviews, Product, Listing} {
		if got := claim(t, q); got.Kind != want {
			t.Errorf("got %s, want %s next", got.Kind, want)
		}
	}
	if _, err := q.Claim(ctx); !errors.Is(err, ErrNoJob) {
		t.Errorf("a duplicate was queued: %v", err)
	}
}

func TestDoneKeepsNothingIfSaveFails(t *testing.T) {
	q := newQueue(t)
	add(t, q, product("A"))
	j := claim(t, q)
	broken := errors.New("broken")
	if err := q.Done(ctx, j, []Link{product("B")}, func(pgx.Tx) error { return broken }); !errors.Is(err, broken) {
		t.Fatalf("got %v, want the save error", err)
	}
	if _, err := q.Claim(ctx); !errors.Is(err, ErrNoJob) {
		t.Errorf("link B was queued despite the failure: %v", err)
	}
	if err := q.Done(ctx, j, nil, nil); err != nil {
		t.Errorf("worker should still hold the URL: %v", err)
	}
}
