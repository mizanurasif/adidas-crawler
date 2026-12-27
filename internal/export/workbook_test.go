package export

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/xuri/excelize/v2"

	"adidas-crawler/internal/parse"
	"adidas-crawler/internal/store"
	"adidas-crawler/internal/testdb"
)

func TestWorkbook(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.Address(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	full := store.ProductData{ProductNo: "A1", URL: "http://shop/A1",
		Product: parse.Product{Name: "=1+1", Keywords: []string{"長袖", "トップス"}, HasPrice: true, PriceYen: 3072},
		Sizes: []parse.SizeValue{
			{Measurement: "胸囲", Size: "S", Text: "78.5cm", HasNumber: true, Number: 78.5, Unit: "cm", Row: 1, Column: 1},
			{Measurement: "胸囲", Size: "M", Text: "82.5cm", HasNumber: true, Number: 82.5, Unit: "cm", Row: 1, Column: 2},
			{Measurement: "着丈", Size: "S", Text: "60-62cm", Row: 2, Column: 1},
		}}
	empty := store.ProductData{ProductNo: "A2", URL: "http://shop/A2", Product: parse.Product{Name: "シャツ"}}
	err = pgx.BeginFunc(ctx, db.Pool(), func(tx pgx.Tx) error {
		if err := store.SaveProduct(ctx, tx, full); err != nil {
			return err
		}
		return store.SaveProduct(ctx, tx, empty)
	})
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "out.xlsx")
	if n, err := Workbook(ctx, db.Pool(), path); err != nil || n != 2 {
		t.Fatalf("got %d products, %v", n, err)
	}
	file, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for _, c := range []struct{ sheet, cell, want string }{
		{"Products", "A2", "A1"},
		{"Products", "E2", "=1+1"}, // text, not a formula
		{"Products", "F2", "3072"},
		{"Products", "N2", "胸囲: S=78.5cm, M=82.5cm\n着丈: S=60-62cm"},
		{"Products", "V2", "長袖,トップス"},
		{"Products", "F3", ""},
		{"SizeChart", "G3", "82.5"},
		{"SizeChart", "F4", "60-62cm"},
		{"SizeChart", "G4", ""},
		{"Coverage", "B2", "1"},
		{"Problems", "B2", "A2"},
	} {
		if got, err := file.GetCellValue(c.sheet, c.cell); err != nil || got != c.want {
			t.Errorf("%s %s: got %q %v, want %q", c.sheet, c.cell, got, err, c.want)
		}
	}
	if formula, _ := file.GetCellFormula("Products", "E2"); formula != "" {
		t.Errorf("the product name became a formula: %s", formula)
	}
}
