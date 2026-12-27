package parse

import (
	"crypto/sha256"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// These match the pages of www.adidas.jp saved in December 2026. The class names
// end in generated letters, so we match only the first part.
const (
	reviewSelector         = `[data-auto-id="review"]`
	reviewIDAttribute      = "data-review-id" // Adidas doesn't show IDs, our fake shop does
	reviewDateSelector     = `[class*="reviews-wrapper_date"]`
	reviewStarSelector     = `[class*="star-mask"]`
	reviewTitleSelector    = `[class*="reviews-wrapper_title"]`
	reviewBodySelector     = `[class*="reviews-wrapper_text"]`
	reviewReviewerSelector = `[class*="reviews-wrapper_user-name"]`
)

// Go describes a date format by writing this exact day: January 2, 2006.
const japaneseDate = "2006年1月2日"

// How full one star is, like 100 in "width: 100%;".
var starWidth = regexp.MustCompile(`width: *([0-9.]+)%`)

// Summary reads the review scores from a product page.
//
// They come from the data inside the page, because the page shows some of them
// only as sliders without numbers, and doesn't show the recommended rate. It
// also names the comfort slider 幅 (width) by mistake.
//
// Adidas keeps two sets of scores: from Japan and from other countries. We
// combine them the way the page does.
func Summary(doc *goquery.Document) ReviewSummary {
	reviews := readPageData(doc).Props.PageProps.InitialState.RatingsReviews
	return combineRatings(reviews.Ratings.Value.Right, reviews.ForeignRatings.Value.Right)
}

func combineRatings(japan, foreign ratings) ReviewSummary {
	count := japan.ReviewCount + foreign.ReviewCount
	if count == 0 {
		return ReviewSummary{}
	}
	if japan.ReviewCount == 0 {
		japan = foreign
	}
	if foreign.ReviewCount == 0 {
		foreign = japan
	}

	// The page shows the average of the two scores, even if one of them comes
	// from many more reviews.
	average := func(names ...string) Number {
		a, okA := japan.score(names...)
		b, okB := foreign.score(names...)
		if !okA || !okB {
			return Number{}
		}
		return Number{Found: true, Value: round2((a + b) / 2)}
	}
	s := ReviewSummary{
		Rating:  Number{Found: true, Value: round2((japan.OverallRating + foreign.OverallRating) / 2)},
		Count:   Number{Found: true, Value: float64(count)},
		Fit:     average("Fit", "Size"), // shoes have Size instead of Fit
		Length:  average("Length"),
		Quality: average("Quality"),
		Comfort: average("Comfort"),
	}

	// This is a share of the reviewers, so here every reviewer counts the same.
	if japan.RecommendedPercent != nil && foreign.RecommendedPercent != nil {
		a, b := float64(japan.ReviewCount), float64(foreign.ReviewCount)
		s.RecommendedPercent = Number{Found: true,
			Value: round2((*japan.RecommendedPercent*a + *foreign.RecommendedPercent*b) / (a + b))}
	}
	return s
}

func round2(x float64) float64 {
	return math.Round(x*100) / 100
}

// Reviews reads every review on a page. An Adidas product page has only the
// newest ones, even if the product has many more.
// If there are none, the result is empty and there is no error.
func Reviews(doc *goquery.Document) ([]Review, error) {
	var reviews []Review
	boxes := doc.Find(reviewSelector)

	for i := 0; i < boxes.Length(); i++ {
		box := boxes.Eq(i)
		r := Review{
			ID:         box.AttrOr(reviewIDAttribute, ""),
			Date:       readDate(text(box.Find(reviewDateSelector).First())),
			Rating:     readStars(box.Find(reviewStarSelector)),
			Title:      text(box.Find(reviewTitleSelector).First()),
			Body:       text(box.Find(reviewBodySelector).First()),
			ReviewerID: text(box.Find(reviewReviewerSelector).First()),
		}

		// A review without stars and without text is not a review. The design
		// has probably changed, so don't save empty rows.
		if !r.Rating.Found && r.Body == "" {
			return nil, fmt.Errorf("review %d has no rating and no text", i+1)
		}
		if r.ID == "" {
			r.ID = makeReviewID(r)
		}
		reviews = append(reviews, r)
	}
	return reviews, nil
}

// makeReviewID makes an ID from what the review says, for a site that doesn't
// give one. The same review always gets the same ID, so reading the page again
// doesn't save it twice.
func makeReviewID(r Review) string {
	all := r.Date.Format("2006-01-02") + "\n" + r.ReviewerID + "\n" + r.Title + "\n" + r.Body
	hash := sha256.Sum256([]byte(all))
	return fmt.Sprintf("%x", hash[:8])
}

// readStars adds up how full the stars of a review are.
func readStars(stars *goquery.Selection) Number {
	total := 0.0
	stars.Each(func(_ int, star *goquery.Selection) {
		if width := starWidth.FindStringSubmatch(star.AttrOr("style", "")); width != nil {
			percent, _ := strconv.ParseFloat(width[1], 64)
			total += percent / 100
		}
	})
	return Number{Found: total > 0, Value: round2(total)}
}

// readDate reads a date like "2021年9月18日".
// If it can't, it returns an empty date.
func readDate(s string) time.Time {
	date, err := time.Parse(japaneseDate, s)
	if err != nil {
		return time.Time{}
	}
	return date
}
