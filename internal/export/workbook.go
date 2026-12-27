// Package export writes the Excel workbook.
package export

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/xuri/excelize/v2"
)

// maxCell is how many characters fit in one Excel cell.
const maxCell = excelize.TotalCellChars

// column is one column of a sheet.
type column struct {
	title string
	width float64
	wrap  bool // break long text over several lines
}

// sheet is a table in the workbook. The query returns its columns in order.
type sheet struct {
	name    string
	columns []column
	query   string
}

// Every sheet has the product number in its first column, to look things up
// from one sheet to another. NULL becomes an empty cell.
var sheets = []sheet{
	{"Products", []column{
		{"Product number", 14, false}, {"Product page URL", 40, false}, {"Breadcrumb", 32, false},
		{"Category", 24, false}, {"Product name", 40, false}, {"Price (yen)", 11, false},
		{"Price as shown", 28, false}, {"Image URLs", 50, false}, {"Available sizes", 30, false},
		{"Sense of the size (1 = small, 5 = big)", 18, false}, {"Description title", 40, true},
		{"Description", 60, true}, {"Description list", 40, true}, {"Size chart", 60, true},
		{"Rating", 9, false}, {"Number of reviews", 11, false}, {"Recommended (%)", 14, false},
		{"Fit rating", 9, false}, {"Length rating", 9, false}, {"Quality rating", 9, false},
		{"Comfort rating", 9, false}, {"Keywords", 40, false},
	}, `
		SELECT product_no, url, array_to_string(breadcrumb, ' / '), category, name, price_yen,
			price_text, array_to_string(image_urls, E'\n'), array_to_string(available_sizes, ', '), size_sense,
			description_title, description, array_to_string(description_bullets, E'\n'),
			(SELECT string_agg(line, E'\n' ORDER BY measurement_order) FROM (
				SELECT measurement_order,
					min(measurement) || ': ' || string_agg(size || '=' || value_text, ', ' ORDER BY size_order) AS line
				FROM size_measurements m WHERE m.product_no = p.product_no
				GROUP BY measurement_order) chart),
			rating::float8, review_count, recommended_percent::float8, fit_rating::float8,
			length_rating::float8, quality_rating::float8, comfort_rating::float8,
			array_to_string(keywords, ',')
		FROM products p ORDER BY product_no`},

	{"SizeChart", []column{
		{"Product number", 14, false}, {"Measurement order", 13, false}, {"Measurement", 18, false},
		{"Size order", 11, false}, {"Size", 11, false}, {"Value as shown", 15, false},
		{"Value", 9, false}, {"Unit", 7, false},
	}, `
		SELECT product_no, measurement_order, measurement, size_order, size, value_text, value::float8, unit
		FROM size_measurements ORDER BY product_no, measurement_order, size_order`},

	{"Coordinated", []column{
		{"Product number", 14, false}, {"Order", 7, false}, {"Coordinated product number", 16, false},
		{"Coordinated product name", 44, false}, {"Price (yen)", 11, false}, {"Price as shown", 28, false},
		{"Image URL", 50, false}, {"Product page URL", 50, false},
	}, `
		SELECT product_no, position, coordinated_product_no, name, price_yen, price_text, image_url, url
		FROM coordinated_products ORDER BY product_no, position`},

	{"Functions", []column{
		{"Product number", 14, false}, {"Order", 7, false}, {"Function", 24, false}, {"Description", 60, true},
	}, `
		SELECT product_no, position, name, description
		FROM special_functions ORDER BY product_no, position`},

	{"Reviews", []column{
		{"Product number", 14, false}, {"Review ID", 20, false}, {"Date", 12, false}, {"Rating", 8, false},
		{"Review title", 32, true}, {"Review description", 70, true}, {"Reviewer ID", 20, false},
	}, `
		SELECT product_no, review_id, review_date, rating::float8, title, body, reviewer_id
		FROM reviews ORDER BY product_no, review_date DESC, review_id`},
}

// Workbook writes everything in the database to an Excel file, replacing it if
// it exists. It returns the number of products.
func Workbook(ctx context.Context, pool *pgxpool.Pool, path string) (int, error) {
	w := writer{file: excelize.NewFile()}
	defer w.file.Close()
	if err := w.makeStyles(); err != nil {
		return 0, err
	}

	// One transaction, so all sheets show the same moment, even during a crawl.
	products := 0
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly},
		func(tx pgx.Tx) error {
			about, err := readAbout(ctx, tx)
			if err != nil {
				return err
			}
			products = about.products
			if err := w.table("About", []column{{"About this file", 24, false}, {"", 110, true}}, about.rows()); err != nil {
				return err
			}

			for _, s := range sheets {
				rows, err := readRows(ctx, tx, s.query)
				if err != nil {
					return fmt.Errorf("read %s: %w", s.name, err)
				}
				if err := w.table(s.name, s.columns, rows); err != nil {
					return fmt.Errorf("write %s: %w", s.name, err)
				}
			}
			return w.coverage(ctx, tx)
		})
	if err != nil {
		return 0, err
	}

	if err := w.file.DeleteSheet("Sheet1"); err != nil { // the empty sheet of a new file
		return 0, err
	}
	w.file.SetActiveSheet(0)
	if err := w.file.SaveAs(path); err != nil {
		return 0, fmt.Errorf("save workbook (is it open in Excel?): %w", err)
	}
	return products, nil
}

func readRows(ctx context.Context, tx pgx.Tx, query string) ([][]any, error) {
	rows, err := tx.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) ([]any, error) { return row.Values() })
}

type writer struct {
	file                     *excelize.File
	header, text, wrap, date int     // styles
	cut                      [][]any // cells that were too long, for the Problems sheet
}

func (w *writer) makeStyles() (err error) {
	newStyle := func(s excelize.Style) int {
		id, e := w.file.NewStyle(&s)
		if e != nil && err == nil {
			err = e
		}
		return id
	}
	dateFormat := "yyyy-mm-dd"
	w.header = newStyle(excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1F2937"}},
		Alignment: &excelize.Alignment{Vertical: "center", WrapText: true},
	})
	w.text = newStyle(excelize.Style{Alignment: &excelize.Alignment{Vertical: "top"}})
	w.wrap = newStyle(excelize.Style{Alignment: &excelize.Alignment{Vertical: "top", WrapText: true}})
	w.date = newStyle(excelize.Style{Alignment: &excelize.Alignment{Vertical: "top"}, CustomNumFmt: &dateFormat})
	return err
}

// table adds a sheet with a header that stays in view and can be filtered.
func (w *writer) table(name string, columns []column, rows [][]any) error {
	if _, err := w.file.NewSheet(name); err != nil {
		return err
	}
	out, err := w.file.NewStreamWriter(name)
	if err != nil {
		return err
	}
	header := make([]any, len(columns))
	for i, c := range columns {
		header[i] = excelize.Cell{StyleID: w.header, Value: c.title}
		if err := out.SetColWidth(i+1, i+1, c.width); err != nil {
			return err
		}
	}
	if err := out.SetPanes(&excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
		return err
	}
	if err := out.SetRow("A1", header, excelize.RowOpts{Height: 32}); err != nil {
		return err
	}
	for r, row := range rows {
		cells := make([]any, len(row))
		for c, value := range row {
			cells[c] = w.cell(name, columns[c], row[0], value)
		}
		if err := out.SetRow(fmt.Sprintf("A%d", r+2), cells); err != nil {
			return err
		}
	}
	if err := out.Flush(); err != nil {
		return err
	}
	last, err := excelize.CoordinatesToCellName(len(columns), len(rows)+1)
	if err != nil {
		return err
	}
	return w.file.AutoFilter(name, "A1:"+last, nil)
}

func (w *writer) cell(sheet string, c column, productNo, value any) excelize.Cell {
	style := w.text
	if c.wrap {
		style = w.wrap
	}
	switch v := value.(type) {
	case time.Time:
		style = w.date
	case string:
		if v == "" {
			value = nil
		} else if len([]rune(v)) > maxCell {
			value = string([]rune(v)[:maxCell])
			w.cut = append(w.cut, []any{"Text cut to fit in a cell", productNo, sheet + ": " + c.title})
		}
	}
	return excelize.Cell{StyleID: style, Value: value}
}

// about describes the export on the first sheet.
type about struct {
	source   string
	products int
	reviews  int
	shown    int // how many reviews the site says there are
}

func readAbout(ctx context.Context, tx pgx.Tx) (about, error) {
	var a about
	err := tx.QueryRow(ctx, `
		SELECT (SELECT coalesce(string_agg(DISTINCT split_part(url, '/', 3), ', '), '') FROM products),
			(SELECT count(*) FROM products), (SELECT count(*) FROM reviews),
			(SELECT coalesce(sum(review_count), 0) FROM products)`,
	).Scan(&a.source, &a.products, &a.reviews, &a.shown)
	return a, err
}

func (a about) rows() [][]any {
	rows := [][]any{
		{"Source", a.source},
		{"Exported on", time.Now().Format("2006-01-02")},
		{"Products", a.products},
		{"Reviews", fmt.Sprintf("%d saved, of %d on the site", a.reviews, a.shown)},
		{"", ""},
		{"Sheet: Products", "One row per product. Image URLs and the description list have one item per line."},
		{"Sheet: SizeChart", "One row per product, measurement and size, in the order of the page's chart. Filter by product number to see one chart."},
		{"Sheet: Coordinated", "Items the page suggests wearing with the product."},
		{"Sheet: Functions", "Special functions, such as CLIMACOOL."},
		{"Sheet: Reviews", "One row per review."},
		{"Sheet: Coverage", "How many products have each field."},
		{"Sheet: Problems", "Products without a size chart, pages that failed and text that was cut."},
		{"", ""},
		{"Empty cells", "The page didn't show the value. Nothing is guessed."},
	}
	if strings.Contains(a.source, "adidas") {
		rows = append(rows,
			[]any{"Size chart", "The product's own measurements (実寸サイズ). The general body sizes (参考サイズ) are left out."},
			[]any{"Ratings", "Adidas keeps separate scores for reviews from Japan and from abroad. If there are both, this is their average, as on the page."},
			[]any{"Recommended (%)", "Not visible on the page. Taken from the data inside it, as a share of all reviewers."},
			[]any{"Reviewer ID", "The name shown with the review. The site shows no other ID."},
			[]any{"Review ID", "Made by the crawler from the review's text, because the site shows none."},
		)
	}
	return rows
}
