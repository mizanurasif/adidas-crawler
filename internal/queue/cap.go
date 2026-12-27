package queue

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// A product must hold a slot before it is crawled, and there are only
// maxProducts slots. It keeps the slot through retries and once it is done, and
// gives it back if it is skipped or fails for good. So the crawl ends with
// exactly maxProducts products, if the site has that many.

// takeSlot reserves a slot for the product. It returns false if none are left.
// Updating the single crawl_state row locks it until the transaction ends, so
// workers take slots one at a time and can't go over the limit.
func (q *Queue) takeSlot(ctx context.Context, tx pgx.Tx, id int64) (bool, error) {
	tag, err := tx.Exec(ctx, `
		UPDATE crawl_state SET product_slots_used = product_slots_used + 1
		WHERE product_slots_used < $1`, q.maxProducts)
	if err != nil {
		return false, fmt.Errorf("take product slot: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if _, err := tx.Exec(ctx, "UPDATE urls SET has_product_slot = true WHERE id = $1", id); err != nil {
		return false, fmt.Errorf("mark product slot: %w", err)
	}
	return true, nil
}

// returnSlot frees the URL's slot for another product. It does nothing if the
// URL has no slot.
func returnSlot(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, `
		WITH freed AS (
			UPDATE urls SET has_product_slot = false
			WHERE id = $1 AND has_product_slot
			RETURNING id)
		UPDATE crawl_state SET product_slots_used = product_slots_used - 1
		WHERE EXISTS (SELECT FROM freed)`, id)
	if err != nil {
		return fmt.Errorf("return product slot: %w", err)
	}
	return nil
}

// HasWork reports whether any URL is being processed or could still be claimed,
// now or after a retry delay or pause. When it returns false, the crawl is over.
func (q *Queue) HasWork(ctx context.Context) (bool, error) {
	var more bool
	err := q.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT FROM urls JOIN sites USING (host)
			WHERE (status = 'working' AND lease_until > now())
			   OR (status IN ('queued', 'working')
			       AND consecutive_blocks < $2
			       AND (kind = 'reviews' OR has_product_slot
			         OR (SELECT product_slots_used FROM crawl_state) < $1)))`,
		q.maxProducts, maxBlocks).Scan(&more)
	if err != nil {
		return false, fmt.Errorf("check for remaining URLs: %w", err)
	}
	return more, nil
}
