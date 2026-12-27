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
		checkNumber(t, want.No, "fit", got.Fit, want.Fit)
		checkNumber(t, want.No, "length", got.Length, want.Length)
		checkNumber(t, want.No, "quality", got.Quality, want.Quality)
		checkNumber(t, want.No, "comfort", got.Comfort, want.Comfort)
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
		<div data-auto-id="review"><div class="reviews-wrapper_text__x">とても良い</div></div>
		<div data-auto-id="review"><div class="reviews-wrapper_text__x">少し小さい</div></div>`)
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
	if _, err := Reviews(readHTML(t, `<div data-auto-id="review"><b>new design</b></div>`)); err == nil {
		t.Error("want an error, because nothing could be read")
	}
}

// These are the real scores of KE3538. Its page shows 4.3 from 1999 reviews.
func TestCombineRatings(t *testing.T) {
	doc := readHTML(t, `<script id="__NEXT_DATA__" type="application/json">
		{"props": {"pageProps": {"initialState": {"ratingsReviews": {
			"ratings": {"value": {"right": {"overallRating": 3.7, "reviewCount": 3, "recommendationPercentage": 67,
				"secondaryRatings": [{"name": "Fit", "averageRating": 2.33}, {"name": "Comfort", "averageRating": 4}]}}},
			"foreignRatings": {"value": {"right": {"overallRating": 4.9, "reviewCount": 1996, "recommendationPercentage": 99,
				"secondaryRatings": [{"name": "Fit", "averageRating": 3.07}, {"name": "Comfort", "averageRating": 4.56}]}}}
		}}}}}</script>`)
	got := Summary(doc)
	checkNumber(t, "KE3538", "rating", got.Rating, 4.3)
	checkNumber(t, "KE3538", "count", got.Count, 1999)
	checkNumber(t, "KE3538", "recommended", got.RecommendedPercent, 98.95)
	checkNumber(t, "KE3538", "fit", got.Fit, 2.7)
	checkNumber(t, "KE3538", "comfort", got.Comfort, 4.28)
	if got.Length.Found {
		t.Errorf("the page has no length score, but got %v", got.Length.Value)
	}
}

func TestReadStars(t *testing.T) {
	doc := readHTML(t, `<i class="star-mask" style="width: 100%;"></i><i class="star-mask" style="width: 50%;"></i>
		<i class="star-mask" style="width: 0%;"></i>`)
	if got := readStars(doc.Find(".star-mask")); got != (Number{true, 1.5}) {
		t.Errorf("got %+v, want 1.5", got)
	}
	if got := readStars(doc.Find(".none")); got.Found {
		t.Errorf("there are no stars, but got %+v", got)
	}
}
