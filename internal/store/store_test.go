package store

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// testDatabase returns an address that points at a new, empty schema, which is
// dropped after the test. Real crawl data is never touched, even if
// TEST_DATABASE_URL points at the crawler's own database.
func testDatabase(t *testing.T) string {
	t.Helper()
	address := os.Getenv("TEST_DATABASE_URL")
	if address == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("test_%d", time.Now().UnixNano())
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := conn.Exec(ctx, "DROP SCHEMA "+name+" CASCADE"); err != nil {
			t.Error(err)
		}
		conn.Close(ctx)
	})

	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	return u.String()
}

func open(t *testing.T, address string) *Store {
	t.Helper()
	s, err := Open(context.Background(), address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func exec(t *testing.T, s *Store, sql string, args ...any) {
	t.Helper()
	if _, err := s.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func TestOpenCreatesTablesWhenProcessesStartTogether(t *testing.T) {
	address := testDatabase(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			s, err := Open(context.Background(), address)
			if err != nil {
				t.Error(err)
				return
			}
			s.Close()
		})
	}
	wg.Wait()

	rows, err := open(t, address).pool.Query(context.Background(),
		"SELECT table_name::text FROM information_schema.tables WHERE table_schema = current_schema() ORDER BY 1")
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"coordinated_products", "crawl_state", "pages", "products", "reviews",
		"sites", "size_measurements", "special_functions", "urls"}
	if !slices.Equal(got, want) {
		t.Errorf("got tables %v, want %v", got, want)
	}
}

func TestOpenAgainKeepsData(t *testing.T) {
	address := testDatabase(t)
	exec(t, open(t, address), "UPDATE crawl_state SET product_slots_used = 7")

	var used int
	err := open(t, address).pool.QueryRow(context.Background(),
		"SELECT product_slots_used FROM crawl_state").Scan(&used)
	if err != nil || used != 7 {
		t.Errorf("got %d slots used, err %v; want 7", used, err)
	}
}

func TestSizeChartKeepsPageOrder(t *testing.T) {
	s := open(t, testDatabase(t))
	exec(t, s, "INSERT INTO products (product_no, url, name) VALUES ('CF7267', 'u', 'ロングスリーブTシャツ')")
	// Saved out of order on purpose.
	exec(t, s, `INSERT INTO size_measurements
		(product_no, measurement_order, size_order, measurement, size, value_text, value, unit) VALUES
		('CF7267', 2, 1, '着丈', '2XS', '59.7cm', 59.7, 'cm'),
		('CF7267', 1, 2, '胸囲', 'XS', '74.5cm', 74.5, 'cm'),
		('CF7267', 1, 1, '胸囲', '2XS', '70.5cm', 70.5, 'cm')`)

	rows, err := s.pool.Query(context.Background(), `SELECT measurement || ' ' || size || ' ' || value_text
		FROM size_measurements ORDER BY product_no, measurement_order, size_order`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"胸囲 2XS 70.5cm", "胸囲 XS 74.5cm", "着丈 2XS 59.7cm"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestSchemaRejectsBadRows(t *testing.T) {
	s := open(t, testDatabase(t))
	exec(t, s, "INSERT INTO sites (host) VALUES ('h')")
	exec(t, s, "INSERT INTO urls (url, host, kind, product_no, priority) VALUES ('a', 'h', 'product', 'P1', 1)")

	for name, tc := range map[string]struct{ sql, constraint string }{
		"same URL twice": {
			"INSERT INTO urls (url, host, kind, priority) VALUES ('a', 'h', 'listing', 1)", "urls_url_key"},
		"same product under another URL": {
			"INSERT INTO urls (url, host, kind, product_no, priority) VALUES ('b', 'h', 'product', 'P1', 1)", "urls_one_per_product"},
		"product without a number": {
			"INSERT INTO urls (url, host, kind, priority) VALUES ('c', 'h', 'product', 1)", "urls_product_no_present"},
		"working without a lease": {
			"UPDATE urls SET status = 'working'", "urls_lease_when_working"},
		"lease without working": {
			"UPDATE urls SET lease_token = gen_random_uuid(), lease_until = now()", "urls_lease_when_working"},
		"second crawl_state row": {
			"INSERT INTO crawl_state (only_row) VALUES (true)", "crawl_state_pkey"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.pool.Exec(context.Background(), tc.sql)
			if err == nil || !strings.Contains(err.Error(), tc.constraint) {
				t.Errorf("got %v, want a %s error", err, tc.constraint)
			}
		})
	}
}

func TestOpenReportsUnreachableDatabase(t *testing.T) {
	_, err := Open(context.Background(), "postgres://u:secret@127.0.0.1:1/d?sslmode=disable")
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("error shows the password: %v", err)
	}
}
