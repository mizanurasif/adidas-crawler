package parse

import (
	"encoding/json"

	"github.com/PuerkitoBio/goquery"
)

const pageDataSelector = "script#__NEXT_DATA__"

// pageData is the part we need of the JSON that Adidas puts inside each product
// page. The page's own scripts read the same data.
type pageData struct {
	Props struct {
		PageProps struct {
			InitialState struct {
				ProductStore struct {
					Products map[string]struct {
						Data savedProduct `json:"data"`
					} `json:"products"`
				} `json:"productStore"`
				RatingsReviews struct {
					Ratings        ratingsBox `json:"ratings"`
					ForeignRatings ratingsBox `json:"foreignRatings"`
				} `json:"ratingsReviews"`
			} `json:"initialState"`
		} `json:"pageProps"`
	} `json:"props"`
}

type savedProduct struct {
	Description struct {
		Text    string   `json:"text"`
		Bullets []string `json:"usps"`
	} `json:"product_description"`
	Views []struct {
		Type     string `json:"type"`
		ImageURL string `json:"image_url"`
	} `json:"view_list"`
}

// imageURLs returns the pictures in the page's order, without the videos.
func (p savedProduct) imageURLs() []string {
	var list []string
	for _, view := range p.Views {
		if view.Type != "videoasset" && view.ImageURL != "" {
			list = append(list, view.ImageURL)
		}
	}
	return list
}

type ratingsBox struct {
	Value struct {
		Right ratings `json:"right"`
	} `json:"value"`
}

type ratings struct {
	OverallRating      float64  `json:"overallRating"`
	ReviewCount        int      `json:"reviewCount"`
	RecommendedPercent *float64 `json:"recommendationPercentage"` // nil if there are no reviews
	Scores             []struct {
		Name    string  `json:"name"`
		Average float64 `json:"averageRating"`
	} `json:"secondaryRatings"`
}

// readPageData returns empty data if the page has none, or if its layout has
// changed. The fields that need it then stay empty.
func readPageData(doc *goquery.Document) pageData {
	var data pageData
	if err := json.Unmarshal([]byte(doc.Find(pageDataSelector).First().Text()), &data); err != nil {
		return pageData{}
	}
	return data
}

func (d pageData) product(productNo string) savedProduct {
	return d.Props.PageProps.InitialState.ProductStore.Products[productNo].Data
}

// score returns the first of these scores that exists.
func (r ratings) score(names ...string) (float64, bool) {
	for _, name := range names {
		for _, s := range r.Scores {
			if s.Name == name {
				return s.Average, true
			}
		}
	}
	return 0, false
}
