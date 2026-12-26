// Package store connects to the database and loads the schema.
package store

import (
	"context"
	_ "embed"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schema string

const (
	connectTimeout = 10 * time.Second

	// schemaLock is an arbitrary number that identifies the lock taken while
	// creating tables. Every crawler process must use the same one.
	schemaLock = 7_202_402
)

// Store gives access to the database. It is safe for use by many workers.
type Store struct {
	pool *pgxpool.Pool
}

func (s *Store) Pool() *pgxpool.Pool {
	return s.pool
}

// Open connects to the database and creates any missing tables. Existing
// tables and their data are left alone. Call Close when finished.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("database settings: %w", err)
	}

	// New doesn't connect, so check now rather than fail in the first worker.
	pingCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	//Ping acquires a connection from the Pool and executes an empty sql statement against it. If the sql returns without error, the database Pool.Ping is considered successful, otherwise, the error is returned.
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to database (is it running?): %w", err)
	}

	if err := createTables(ctx, pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("create tables: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close waits for running queries to finish and closes every connection.
func (s *Store) Close() {
	s.pool.Close()
}

// CountURLs returns how many URLs are in each state, such as "queued" or "done".
// States with no URLs are missing from the map, so reading them gives 0.
func (s *Store) CountURLs(ctx context.Context) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, "SELECT status, count(*) FROM urls GROUP BY status")
	if err != nil {
		return nil, fmt.Errorf("count URLs: %w", err)
	}

	counts := make(map[string]int)
	var status string
	var n int
	//For each row it scans into the elements of scans and calls fn
	_, err = pgx.ForEachRow(rows, []any{&status, &n}, func() error {
		counts[status] = n
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("count URLs: %w", err)
	}
	return counts, nil
}

// createTables runs schema.sql in one transaction, so it applies fully or not
// at all. The lock makes processes that start together take turns: without it,
// two of them could try to create the same table and one would fail.
func createTables(ctx context.Context, pool *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", schemaLock); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, schema)
		return err
	})
}
