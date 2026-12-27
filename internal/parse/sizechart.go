package parse

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// 実寸サイズ means the measured size of this product. The same window also has
// tables called 参考サイズ. Those are body sizes, the same for every product, so
// we don't read them.
const sizeChartSelector = `table[aria-label="実寸サイズ"]`

// A number and maybe a unit after it, like "82.5cm" or "82.5".
var numberAndUnit = regexp.MustCompile(`^([0-9]+\.?[0-9]*) *([a-zA-Z]*)$`)

// SizeChart reads every cell of the size chart, row by row.
//
// The chart looks like this:
//
//	|      | S      | M      |
//	| 胸囲 | 78.5cm | 82.5cm |
//	| 着丈 | 63.7cm | 65.7cm |
//
// If the page has no size chart, the result is empty and there is no error.
func SizeChart(doc *goquery.Document) ([]SizeValue, error) {
	rows := readTable(doc.Find(sizeChartSelector).First())
	if len(rows) == 0 {
		return nil, nil
	}

	// The first row has the sizes. Its first cell is just the empty corner.
	sizes := rows[0]

	var values []SizeValue
	for r := 1; r < len(rows); r++ {
		row := rows[r]

		// If a row is longer or shorter than the first one, we can't be sure
		// which size each value belongs to. A wrong size is worse than an
		// error, so we stop here.
		if len(row) != len(sizes) {
			return nil, fmt.Errorf("size chart row %d has %d cells, but the first row has %d", r, len(row), len(sizes))
		}

		// The first cell is the name of the measurement, the rest are values.
		for c := 1; c < len(row); c++ {
			if row[c] == "" {
				continue // nothing written in this cell
			}
			value := SizeValue{
				Measurement: row[0],
				Size:        sizes[c],
				Text:        row[c],
				Row:         r,
				Column:      c,
			}
			value.Number, value.Unit, value.HasNumber = splitNumber(row[c])
			values = append(values, value)
		}
	}
	return values, nil
}

// readTable returns the text of every cell in an HTML table.
func readTable(table *goquery.Selection) [][]string {
	var rows [][]string
	table.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		var row []string
		tr.Find("th, td").Each(func(_ int, cell *goquery.Selection) {
			row = append(row, strings.TrimSpace(cell.Text()))
		})
		rows = append(rows, row)
	})
	return rows
}

// splitNumber turns "82.5cm" into 82.5 and "cm".
// It returns false if the text is not one simple number.
func splitNumber(text string) (float64, string, bool) {
	parts := numberAndUnit.FindStringSubmatch(text)
	if parts == nil {
		return 0, "", false
	}
	number, err := strconv.ParseFloat(parts[1], 64)
	if err != nil {
		return 0, "", false
	}
	return number, parts[2], true
}
