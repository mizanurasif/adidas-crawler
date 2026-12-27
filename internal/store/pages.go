package store

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/jackc/pgx/v5"

	"adidas-crawler/internal/fetch"
)

// SavePage stores the raw page of a URL, replacing any older copy.
func (s *Store) SavePage(ctx context.Context, urlID int64, p fetch.Page) error {
	var body bytes.Buffer
	zip := gzip.NewWriter(&body)
	if _, err := zip.Write(p.Body); err != nil {
		return fmt.Errorf("compress page: %w", err)
	}
	if err := zip.Close(); err != nil {
		return fmt.Errorf("compress page: %w", err)
	}

	_, err := s.pool.Exec(ctx, `
		INSERT INTO pages (url_id, status_code, final_url, body_gzip)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (url_id) DO UPDATE
		SET status_code = excluded.status_code, final_url = excluded.final_url,
		    body_gzip = excluded.body_gzip, fetched_at = now()`,
		urlID, p.StatusCode, p.FinalURL, body.Bytes())
	if err != nil {
		return fmt.Errorf("save page: %w", err)
	}
	return nil
}

// LoadPage returns the saved page of a URL, or false if there is none.
func (s *Store) LoadPage(ctx context.Context, urlID int64) (fetch.Page, bool, error) {
	var p fetch.Page
	var body []byte
	err := s.pool.QueryRow(ctx,
		"SELECT status_code, final_url, body_gzip FROM pages WHERE url_id = $1", urlID,
	).Scan(&p.StatusCode, &p.FinalURL, &body)
	if errors.Is(err, pgx.ErrNoRows) {
		return fetch.Page{}, false, nil
	}
	if err != nil {
		return fetch.Page{}, false, fmt.Errorf("load page: %w", err)
	}

	zip, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return fetch.Page{}, false, fmt.Errorf("decompress page: %w", err)
	}
	if p.Body, err = io.ReadAll(zip); err != nil {
		return fetch.Page{}, false, fmt.Errorf("decompress page: %w", err)
	}
	return p, true, nil
}
