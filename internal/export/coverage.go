package export

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// coverage adds two sheets that show what is missing, and why if we know.
func (w *writer) coverage(ctx context.Context, tx pgx.Tx) error {
	rows, err := readRows(ctx, tx, `
		WITH fields (position, name, has) AS (
			SELECT f.* FROM products p, LATERAL (VALUES
				(1, 'Size chart', EXISTS (SELECT FROM size_measurements m WHERE m.product_no = p.product_no)),
				(2, 'Breadcrumb', breadcrumb <> '{}'),
				(3, 'Category', category IS NOT NULL),
				(4, 'Price', price_yen IS NOT NULL),
				(5, 'Image URLs', image_urls <> '{}'),
				(6, 'Available sizes', available_sizes <> '{}'),
				(7, 'Sense of the size', size_sense IS NOT NULL),
				(8, 'Description title', description_title IS NOT NULL),
				(9, 'Description', description IS NOT NULL),
				(10, 'Description list', description_bullets <> '{}'),
				(11, 'Coordinated products', EXISTS (SELECT FROM coordinated_products c WHERE c.product_no = p.product_no)),
				(12, 'Special functions', EXISTS (SELECT FROM special_functions s WHERE s.product_no = p.product_no)),
				(13, 'Rating', rating IS NOT NULL),
				(14, 'Recommended (%)', recommended_percent IS NOT NULL),
				(15, 'Fit rating', fit_rating IS NOT NULL),
				(16, 'Length rating', length_rating IS NOT NULL),
				(17, 'Quality rating', quality_rating IS NOT NULL),
				(18, 'Comfort rating', comfort_rating IS NOT NULL),
				(19, 'Reviews', EXISTS (SELECT FROM reviews r WHERE r.product_no = p.product_no)),
				(20, 'Keywords', keywords <> '{}')
			) f)
		SELECT name, count(*) FILTER (WHERE has), count(*) FILTER (WHERE NOT has)
		FROM fields GROUP BY position, name ORDER BY position`)
	if err != nil {
		return fmt.Errorf("read coverage: %w", err)
	}
	if err := w.table("Coverage", []column{
		{"Field", 24, false}, {"Products with it", 18, false}, {"Products without it", 20, false},
	}, rows); err != nil {
		return fmt.Errorf("write coverage: %w", err)
	}

	problems, err := readRows(ctx, tx, `
		SELECT problem, item, reason FROM (
			SELECT 1 AS position, 'URL ' || status AS problem, url AS item, last_error AS reason
			FROM urls WHERE status IN ('failed', 'skipped')
			UNION ALL
			SELECT 2, 'No size chart', product_no, 'the page does not show one'
			FROM products p WHERE NOT EXISTS (SELECT FROM size_measurements m WHERE m.product_no = p.product_no)
			UNION ALL
			SELECT 3, 'Reviews missing', product_no, saved || ' of ' || review_count || ' saved'
			FROM (SELECT product_no, review_count,
					(SELECT count(*) FROM reviews r WHERE r.product_no = p.product_no) AS saved
				FROM products p) counted
			WHERE saved < review_count
		) problems ORDER BY position, item`)
	if err != nil {
		return fmt.Errorf("read problems: %w", err)
	}
	if err := w.table("Problems", []column{
		{"Problem", 26, false}, {"Product or URL", 60, false}, {"Reason", 60, true},
	}, append(problems, w.cut...)); err != nil {
		return fmt.Errorf("write problems: %w", err)
	}
	return nil
}
