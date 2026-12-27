package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"adidas-crawler/internal/parse"
)

// ProductData is everything we read from one product page.
type ProductData struct {
	ProductNo string
	URL       string
	Product   parse.Product
	Sizes     []parse.SizeValue
	Summary   parse.ReviewSummary
}

// SaveProduct saves one product page. If the product is already saved, the new
// data replaces the old data.
//
// It runs inside the caller's transaction, tx. So the product and the "done"
// mark of its URL are saved together, or not at all.
func SaveProduct(ctx context.Context, tx pgx.Tx, data ProductData) error {
	if err := saveProductRow(ctx, tx, data); err != nil {
		return fmt.Errorf("save product %s: %w", data.ProductNo, err)
	}
	if err := saveSizes(ctx, tx, data.ProductNo, data.Sizes); err != nil {
		return fmt.Errorf("save sizes of %s: %w", data.ProductNo, err)
	}
	if err := saveCoordinated(ctx, tx, data.ProductNo, data.Product.Coordinated); err != nil {
		return fmt.Errorf("save coordinated products of %s: %w", data.ProductNo, err)
	}
	if err := saveFunctions(ctx, tx, data.ProductNo, data.Product.Functions); err != nil {
		return fmt.Errorf("save functions of %s: %w", data.ProductNo, err)
	}
	return nil
}

func saveProductRow(ctx context.Context, tx pgx.Tx, data ProductData) error {
	p := data.Product
	s := data.Summary

	// "excluded" is the new row that we tried to insert.
	_, err := tx.Exec(ctx, `
		INSERT INTO products (
			product_no, url, name, category, breadcrumb,
			price_text, price_yen, image_urls, available_sizes, size_sense,
			description_title, description, description_bullets, keywords,
			rating, review_count, recommended_percent,
			fit_rating, length_rating, quality_rating, comfort_rating
		) VALUES (
			@product_no, @url, @name, @category, @breadcrumb,
			@price_text, @price_yen, @image_urls, @available_sizes, @size_sense,
			@description_title, @description, @description_bullets, @keywords,
			@rating, @review_count, @recommended_percent,
			@fit_rating, @length_rating, @quality_rating, @comfort_rating
		)
		ON CONFLICT (product_no) DO UPDATE SET
			url                 = excluded.url,
			name                = excluded.name,
			category            = excluded.category,
			breadcrumb          = excluded.breadcrumb,
			price_text          = excluded.price_text,
			price_yen           = excluded.price_yen,
			image_urls          = excluded.image_urls,
			available_sizes     = excluded.available_sizes,
			size_sense          = excluded.size_sense,
			description_title   = excluded.description_title,
			description         = excluded.description,
			description_bullets = excluded.description_bullets,
			keywords            = excluded.keywords,
			rating              = excluded.rating,
			review_count        = excluded.review_count,
			recommended_percent = excluded.recommended_percent,
			fit_rating          = excluded.fit_rating,
			length_rating       = excluded.length_rating,
			quality_rating      = excluded.quality_rating,
			comfort_rating      = excluded.comfort_rating,
			saved_at            = now()`,
		pgx.NamedArgs{
			"product_no":          data.ProductNo,
			"url":                 data.URL,
			"name":                p.Name,
			"category":            textOrNull(p.Category),
			"breadcrumb":          listOrEmpty(p.Breadcrumb),
			"price_text":          textOrNull(p.PriceText),
			"price_yen":           intOrNull(p.PriceYen, p.HasPrice),
			"image_urls":          listOrEmpty(p.ImageURLs),
			"available_sizes":     listOrEmpty(p.AvailableSizes),
			"size_sense":          textOrNull(p.SizeSense),
			"description_title":   textOrNull(p.DescriptionTitle),
			"description":         textOrNull(p.Description),
			"description_bullets": listOrEmpty(p.Bullets),
			"keywords":            listOrEmpty(p.Keywords),
			"rating":              numberOrNull(s.Rating),
			"review_count":        intOrNull(int(s.Count.Value), s.Count.Found),
			"recommended_percent": numberOrNull(s.RecommendedPercent),
			"fit_rating":          numberOrNull(s.Fit),
			"length_rating":       numberOrNull(s.Length),
			"quality_rating":      numberOrNull(s.Quality),
			"comfort_rating":      numberOrNull(s.Comfort),
		})
	return err
}

// saveSizes deletes the old size chart first, then adds the new one. If the new
// chart is smaller, no old cells are left behind. The next two functions do the
// same for their tables.
func saveSizes(ctx context.Context, tx pgx.Tx, productNo string, sizes []parse.SizeValue) error {
	if _, err := tx.Exec(ctx, "DELETE FROM size_measurements WHERE product_no = $1", productNo); err != nil {
		return err
	}
	for _, cell := range sizes {
		var number any // nil becomes NULL in the database
		if cell.HasNumber {
			number = cell.Number
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO size_measurements
				(product_no, measurement_order, size_order, measurement, size, value_text, value, unit)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			productNo, cell.Row, cell.Column, cell.Measurement, cell.Size, cell.Text, number, textOrNull(cell.Unit))
		if err != nil {
			return err
		}
	}
	return nil
}

func saveCoordinated(ctx context.Context, tx pgx.Tx, productNo string, items []parse.CoordinatedProduct) error {
	if _, err := tx.Exec(ctx, "DELETE FROM coordinated_products WHERE product_no = $1", productNo); err != nil {
		return err
	}
	for i, item := range items {
		_, err := tx.Exec(ctx, `
			INSERT INTO coordinated_products
				(product_no, position, coordinated_product_no, name, price_text, price_yen, image_url, url)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			productNo, i+1, textOrNull(item.ProductNo), textOrNull(item.Name), textOrNull(item.PriceText),
			intOrNull(item.PriceYen, item.HasPrice), textOrNull(item.ImageURL), textOrNull(item.URL))
		if err != nil {
			return err
		}
	}
	return nil
}

func saveFunctions(ctx context.Context, tx pgx.Tx, productNo string, functions []parse.SpecialFunction) error {
	if _, err := tx.Exec(ctx, "DELETE FROM special_functions WHERE product_no = $1", productNo); err != nil {
		return err
	}
	for i, f := range functions {
		_, err := tx.Exec(ctx, `
			INSERT INTO special_functions (product_no, position, name, description)
			VALUES ($1, $2, $3, $4)`,
			productNo, i+1, f.Name, textOrNull(f.Description))
		if err != nil {
			return err
		}
	}
	return nil
}

// SaveReviews saves the reviews of one review page. The product must be saved
// before its reviews.
//
// A product can have many review pages, so we don't delete the old reviews here.
// That would remove the reviews of the other pages.
func SaveReviews(ctx context.Context, tx pgx.Tx, productNo string, reviews []parse.Review) error {
	for _, r := range reviews {
		_, err := tx.Exec(ctx, `
			INSERT INTO reviews (product_no, review_id, review_date, rating, title, body, reviewer_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (product_no, review_id) DO UPDATE SET
				review_date = excluded.review_date,
				rating      = excluded.rating,
				title       = excluded.title,
				body        = excluded.body,
				reviewer_id = excluded.reviewer_id`,
			productNo, r.ID, dateOrNull(r.Date), numberOrNull(r.Rating),
			textOrNull(r.Title), textOrNull(r.Body), textOrNull(r.ReviewerID))
		if err != nil {
			return fmt.Errorf("save review %s of %s: %w", r.ID, productNo, err)
		}
	}
	return nil
}

// The small functions below turn a missing value into nil. The database saves
// nil as NULL, which means "the page didn't show this".

func textOrNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func numberOrNull(n parse.Number) any {
	if !n.Found {
		return nil
	}
	return n.Value
}

func intOrNull(value int, found bool) any {
	if !found {
		return nil
	}
	return value
}

func dateOrNull(d time.Time) any {
	if d.IsZero() {
		return nil
	}
	return d
}

// listOrEmpty is needed because the list columns don't accept NULL. A list with
// nothing in it is saved as an empty list.
func listOrEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
