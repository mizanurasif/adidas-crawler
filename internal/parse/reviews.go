package parse

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// These match our fake shop. Change them when we see the real Adidas page.
const (
	summaryRatingSelector      = ".reviewSummary .rating"
	summaryCountSelector       = ".reviewSummary .count"
	summaryRecommendedSelector = ".reviewSummary .recommended"
	summaryLabelSelector       = ".reviewSummary dt"

	reviewSelector         = ".review"
	reviewIDAttribute      = "data-review-id"
	reviewDateSelector     = ".reviewDate"
	reviewRatingSelector   = ".reviewRating"
	reviewTitleSelector    = "h3"
	reviewBodySelector     = "p"
	reviewReviewerSelector = ".reviewer"
)

// Go describes a date format by writing this exact day: January 2, 2006.
const japaneseDate = "2006年1月2日"

// The first number in a text, like 2.6 in "2.6 / 5" or 1,234 in "1,234件".
var firstNumber = regexp.MustCompile(`[0-9][0-9,]*\.?[0-9]*`)

// Summary reads the review scores from a product page.
func Summary(doc *goquery.Document) ReviewSummary {
	s := ReviewSummary{
		Rating:             readNumber(text(doc.Find(summaryRatingSelector).First())),
		Count:              readNumber(text(doc.Find(summaryCountSelector).First())),
		RecommendedPercent: readNumber(text(doc.Find(summaryRecommendedSelector).First())),
	}

	// The other scores are pictures of a slider. The number is only in the
	// title of the picture, like title="2.6 / 5". The label before the picture
	// tells us which score it is.
	doc.Find(summaryLabelSelector).Each(func(_ int, label *goquery.Selection) {
		score := readNumber(label.Next().Find("img").AttrOr("title", ""))

		switch text(label) {
		case "フィット感":
			s.Fit = score
		case "丈感":
			s.Length = score
		case "品質":
			s.Quality = score
		case "着心地":
			s.Comfort = score
		}
	})
	return s
}

// Reviews reads every review on one review page.
// If there are none, the result is empty and there is no error.
func Reviews(doc *goquery.Document) ([]Review, error) {
	var reviews []Review
	boxes := doc.Find(reviewSelector)

	for i := 0; i < boxes.Length(); i++ {
		box := boxes.Eq(i)
		r := Review{
			ID:         box.AttrOr(reviewIDAttribute, ""),
			Date:       readDate(text(box.Find(reviewDateSelector).First())),
			Rating:     readNumber(text(box.Find(reviewRatingSelector).First())),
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

// readNumber finds the first number in a text.
func readNumber(s string) Number {
	found := firstNumber.FindString(s)
	if found == "" {
		return Number{}
	}
	value, err := strconv.ParseFloat(strings.ReplaceAll(found, ",", ""), 64)
	if err != nil {
		return Number{}
	}
	return Number{Found: true, Value: value}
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
