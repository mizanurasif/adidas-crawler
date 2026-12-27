package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"adidas-crawler/internal/parse"
	"adidas-crawler/internal/testdb"
)

func number(value float64) parse.Number {
	return parse.Number{Found: true, Value: value}
}

// fullProduct is a product where every field has a value.
func fullProduct() ProductData {
	return ProductData{
		ProductNo: "CF7267",
		URL:       "https://shop/products/CF7267",
		Product: parse.Product{
			Name:             "ロングスリーブTシャツ",
			Category:         "メンズ ジム・トレーニング",
			Breadcrumb:       []string{"トップ", "メンズ"},
			PriceText:        "¥3,072(税込)",
			HasPrice:         true,
			PriceYen:         3072,
			ImageURLs:        []string{"https://shop/1.jpg", "https://shop/2.jpg"},
			AvailableSizes:   []string{"M", "O (XL)"},
			SizeSense:        "2.6 / 5",
			DescriptionTitle: "ハイパフォーマンスレイヤー",
			Description:      "説明",
			Bullets:          []string{"色：ブラック"},
			Keywords:         []string{"ウェア・服", "長袖"},
			Coordinated: []parse.CoordinatedProduct{{
				ProductNo: "CD1234", Name: "ロングタイツ", PriceText: "¥2,744", HasPrice: true, PriceYen: 2744,
				ImageURL: "https://shop/3.jpg", URL: "https://shop/products/CD1234",
			}},
			Functions: []parse.SpecialFunction{
				{Name: "クライマクール", Description: "涼しい"},
				{Name: "UPF50", Description: "紫外線カット"},
			},
		},
		Sizes: []parse.SizeValue{
			{Measurement: "胸囲", Size: "S", Text: "78.5cm", HasNumber: true, Number: 78.5, Unit: "cm", Row: 1, Column: 1},
			{Measurement: "胸囲", Size: "M", Text: "80-85cm", Row: 1, Column: 2},
		},
		Summary: parse.ReviewSummary{
			Rating: number(4.4), Count: number(13), RecommendedPercent: number(100),
			Fit: number(2.6), Length: number(3), Quality: number(4.5), Comfort: number(4.2),
		},
	}
}

func saveProduct(t *testing.T, s *Store, data ProductData) {
	t.Helper()
	ctx := context.Background()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return SaveProduct(ctx, tx, data)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func saveReviews(t *testing.T, s *Store, productNo string, reviews ...parse.Review) {
	t.Helper()
	ctx := context.Background()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return SaveReviews(ctx, tx, productNo, reviews)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// checkRows runs a query that returns one text column and compares the rows.
func checkRows(t *testing.T, s *Store, sql string, want ...string) {
	t.Helper()
	rows, err := s.pool.Query(context.Background(), sql)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s\n got %q\nwant %q", sql, got, want)
	}
}

// The queries below join all columns of a row into one text, so a value that
// was saved in the wrong column makes the test fail.
const (
	productRow = `SELECT concat_ws('|', product_no, url, name, category, breadcrumb, price_text, price_yen,
		image_urls, available_sizes, size_sense, description_title, description, description_bullets, keywords,
		rating, review_count, recommended_percent, fit_rating, length_rating, quality_rating, comfort_rating) FROM products`
	sizeRows = `SELECT concat_ws('|', measurement_order, size_order, measurement, size, value_text,
		coalesce(value::text, 'NULL'), coalesce(unit, 'NULL')) FROM size_measurements ORDER BY measurement_order, size_order`
	coordinatedRows = `SELECT concat_ws('|', position, coordinated_product_no, name, price_text, price_yen, image_url, url)
		FROM coordinated_products ORDER BY position`
	functionRows = `SELECT concat_ws('|', position, name, description) FROM special_functions ORDER BY position`
	reviewRows   = `SELECT concat_ws('|', review_id, review_date, rating, title, body, reviewer_id) FROM reviews ORDER BY review_id`
)

func TestSaveProductKeepsEveryField(t *testing.T) {
	s := open(t, testdb.Address(t))
	saveProduct(t, s, fullProduct())
	saveProduct(t, s, fullProduct()) // saving again must not add anything

	checkRows(t, s, productRow, `CF7267|https://shop/products/CF7267|ロングスリーブTシャツ|メンズ ジム・トレーニング|`+
		`{トップ,メンズ}|¥3,072(税込)|3072|{https://shop/1.jpg,https://shop/2.jpg}|{M,"O (XL)"}|2.6 / 5|`+
		`ハイパフォーマンスレイヤー|説明|{色：ブラック}|{ウェア・服,長袖}|4.40|13|100.00|2.60|3.00|4.50|4.20`)
	checkRows(t, s, sizeRows, "1|1|胸囲|S|78.5cm|78.5|cm", "1|2|胸囲|M|80-85cm|NULL|NULL")
	checkRows(t, s, coordinatedRows, "1|CD1234|ロングタイツ|¥2,744|2744|https://shop/3.jpg|https://shop/products/CD1234")
	checkRows(t, s, functionRows, "1|クライマクール|涼しい", "2|UPF50|紫外線カット")
}

// The page was updated: now it shows only a name. The old data must be gone,
// but the reviews come from other pages, so they must stay.
func TestSavingAgainRemovesOldData(t *testing.T) {
	s := open(t, testdb.Address(t))
	saveProduct(t, s, fullProduct())
	saveReviews(t, s, "CF7267", parse.Review{ID: "1", Rating: number(5)})

	saveProduct(t, s, ProductData{ProductNo: "CF7267", URL: "new", Product: parse.Product{Name: "new name"}})

	// concat_ws leaves out NULL, so only the empty lists are left here.
	checkRows(t, s, productRow, "CF7267|new|new name|{}|{}|{}|{}|{}")
	checkRows(t, s, sizeRows)
	checkRows(t, s, coordinatedRows)
	checkRows(t, s, functionRows)
	checkRows(t, s, reviewRows, "1|5.00")
}

func TestSaveReviews(t *testing.T) {
	s := open(t, testdb.Address(t))
	saveProduct(t, s, fullProduct())
	first := parse.Review{ID: "1", Date: time.Date(2021, 9, 18, 0, 0, 0, 0, time.UTC), Rating: number(5),
		Title: "快適", Body: "良い", ReviewerID: "kentaku"}
	second := parse.Review{ID: "2", Body: "普通"}

	saveReviews(t, s, "CF7267", first)
	saveReviews(t, s, "CF7267", second) // the next page must not remove the first one
	first.Title = "とても快適"
	saveReviews(t, s, "CF7267", first) // same ID, so it is updated and not added

	checkRows(t, s, reviewRows, "1|2021-09-18|5.00|とても快適|良い|kentaku", "2|普通")
}

func TestSaveProductIsUndoneWithTheTransaction(t *testing.T) {
	s := open(t, testdb.Address(t))
	ctx := context.Background()
	problem := errors.New("something went wrong later")
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := SaveProduct(ctx, tx, fullProduct()); err != nil {
			t.Error(err)
		}
		return problem
	})
	if !errors.Is(err, problem) {
		t.Fatalf("got %v", err)
	}
	checkRows(t, s, productRow)
	checkRows(t, s, sizeRows)
}
