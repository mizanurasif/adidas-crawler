package parse

import (
	"fmt"
	"strconv"
	"testing"

	"adidas-crawler/internal/fakesite"
)

func TestSummaryOfFakeShop(t *testing.T) {
	shop := fakesite.New(20, fakesite.Faults{})
	for _, want := range shop.Products() {
		got := Summary(fakePage(t, shop, "/products/"+want.No))

		if len(want.Reviews) == 0 {
			if got != (ReviewSummary{}) {
				t.Errorf("%s has no reviews, but got %+v", want.No, got)
			}
			continue
		}

		rating, err := strconv.ParseFloat(want.Rating, 64)
		if err != nil {
			t.Fatal(err)
		}
		checkNumber(t, want.No, "rating", got.Rating, rating)
		checkNumber(t, want.No, "count", got.Count, float64(len(want.Reviews)))
		checkNumber(t, want.No, "recommended", got.RecommendedPercent, float64(want.Recommended))
		// Every fake product has these same four scores.
		checkNumber(t, want.No, "fit", got.Fit, 2.6)
		checkNumber(t, want.No, "length", got.Length, 3.0)
		checkNumber(t, want.No, "quality", got.Quality, 4.5)
		checkNumber(t, want.No, "comfort", got.Comfort, 4.2)
	}
}

func checkNumber(t *testing.T, product, field string, got Number, want float64) {
	t.Helper()
	if !got.Found || got.Value != want {
		t.Errorf("%s: got %s %+v, want %v", product, field, got, want)
	}
}

// Read all review pages of 20 fake products and compare every review.
func TestReviewsOfFakeShop(t *testing.T) {
	shop := fakesite.New(20, fakesite.Faults{})
	for _, product := range shop.Products() {
		var got []Review
		for page := 1; len(got) < len(product.Reviews); page++ {
			address := fmt.Sprintf("/reviews/%s?page=%d", product.No, page)
			reviews, err := Reviews(fakePage(t, shop, address))
			if err != nil {
				t.Fatal(err)
			}
			if len(reviews) == 0 {
				t.Fatalf("%s: no reviews on page %d", product.No, page)
			}
			got = append(got, reviews...)
		}

		if len(got) != len(product.Reviews) {
			t.Fatalf("%s: got %d reviews, want %d", product.No, len(got), len(product.Reviews))
		}
		for i, want := range product.Reviews {
			checkText(t, product.No, "review ID", got[i].ID, want.ID)
			checkText(t, product.No, "review title", got[i].Title, want.Title)
			checkText(t, product.No, "reviewer", got[i].ReviewerID, want.Reviewer)
			// The line break in the original becomes a space.
			checkText(t, product.No, "review body", got[i].Body, "174cm73kgで、Lを購入しました。 快適なフィットです。")
			checkNumber(t, product.No, "review rating", got[i].Rating, float64(want.Rating))
			if !got[i].Date.Equal(want.Date) {
				t.Errorf("%s: got date %s, want %s", product.No, got[i].Date, want.Date)
			}
		}
	}
}

func TestReviewWithoutAnIDGetsOne(t *testing.T) {
	doc := readHTML(t, `
		<div class="review"><span class="reviewRating">5</span><p>とても良い</p></div>
		<div class="review"><span class="reviewRating">4</span><p>少し小さい</p></div>`)
	first, err := Reviews(doc)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Reviews(doc)
	if err != nil {
		t.Fatal(err)
	}
	if first[0].ID == "" || first[0].ID == first[1].ID {
		t.Errorf("different reviews need different IDs, got %q and %q", first[0].ID, first[1].ID)
	}
	if first[0].ID != second[0].ID {
		t.Errorf("the same review got two IDs: %q and %q", first[0].ID, second[0].ID)
	}
	if !first[0].Date.IsZero() {
		t.Errorf("the date is not on the page, but got %s", first[0].Date)
	}
}

func TestEmptyReviewIsAnError(t *testing.T) {
	if _, err := Reviews(readHTML(t, `<div class="review"><b>new design</b></div>`)); err == nil {
		t.Error("want an error, because nothing could be read")
	}
}

func TestReadNumber(t *testing.T) {
	tests := []struct {
		text string
		want Number
	}{
		{"2.6 / 5", Number{true, 2.6}},
		{"95%", Number{true, 95}},
		{"1,234件", Number{true, 1234}},
		{"0", Number{true, 0}},
		{"なし", Number{}},
		{"", Number{}},
	}
	for _, test := range tests {
		if got := readNumber(test.text); got != test.want {
			t.Errorf("%q: got %+v, want %+v", test.text, got, test.want)
		}
	}
}
