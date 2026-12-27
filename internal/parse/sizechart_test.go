package parse

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"adidas-crawler/internal/fakesite"
)

func readHTML(t *testing.T, html string) *goquery.Document {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// fakePage gets a page from the fake shop, without starting a real server.
func fakePage(t *testing.T, shop *fakesite.Site, path string) *goquery.Document {
	t.Helper()
	response := httptest.NewRecorder()
	shop.Handler().ServeHTTP(response, httptest.NewRequest("GET", path, nil))
	if response.Code != 200 {
		t.Fatalf("%s: got status %d", path, response.Code)
	}
	return readHTML(t, response.Body.String())
}

// Read the chart of 20 fake products and compare every cell with the original.
// Some of them have no chart, and some have extra measurements.
func TestSizeChartOfFakeShop(t *testing.T) {
	shop := fakesite.New(20, fakesite.Faults{})
	for _, product := range shop.Products() {
		got, err := SizeChart(fakePage(t, shop, "/products/"+product.No))
		if err != nil {
			t.Fatal(err)
		}

		sizes := product.ChartSizes()
		if len(got) != len(product.Chart)*len(sizes) {
			t.Errorf("%s: got %d cells, want %d", product.No, len(got), len(product.Chart)*len(sizes))
			continue
		}
		i := 0
		for r, row := range product.Chart {
			for c, text := range row.Values {
				cell := got[i]
				if cell.Measurement != row.Name || cell.Size != sizes[c] || cell.Text != text ||
					cell.Row != r+1 || cell.Column != c+1 {
					t.Errorf("%s: got %+v, want %s %s %s", product.No, cell, row.Name, sizes[c], text)
				}
				i++
			}
		}
	}
}

func TestSizeChartSkipsEmptyCells(t *testing.T) {
	got, err := SizeChart(readHTML(t, `<table aria-label="実寸サイズ">
		<tr><th></th><th>S</th><th>M</th><th>L</th></tr>
		<tr><th>胸囲</th><td> 78.5cm </td><td></td><td>86.5cm</td></tr>
	</table>`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d cells, want 2", len(got))
	}
	// L must still be in column 3, even though M is empty.
	if got[0].Size != "S" || got[0].Text != "78.5cm" || got[1].Size != "L" || got[1].Column != 3 {
		t.Errorf("got %+v", got)
	}
}

func TestSizeChartWithWrongRowLengthIsAnError(t *testing.T) {
	_, err := SizeChart(readHTML(t, `<table aria-label="実寸サイズ">
		<tr><th></th><th>S</th><th>M</th></tr>
		<tr><th>胸囲</th><td>78.5cm</td></tr>
	</table>`))
	if err == nil {
		t.Error("want an error, because one value is missing")
	}
}

func TestSplitNumber(t *testing.T) {
	tests := []struct {
		text   string
		number float64
		unit   string
		ok     bool
	}{
		{"82.5cm", 82.5, "cm", true},
		{"82 cm", 82, "cm", true},
		{"82.5", 82.5, "", true},
		{"70-75cm", 0, "", false},
		{"-", 0, "", false},
		{"フリー", 0, "", false},
	}
	for _, test := range tests {
		number, unit, ok := splitNumber(test.text)
		if number != test.number || unit != test.unit || ok != test.ok {
			t.Errorf("%q: got %v %q %v", test.text, number, unit, ok)
		}
	}
}
