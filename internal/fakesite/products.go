package fakesite

import (
	"fmt"
	"strconv"
	"time"
)

// Product is everything the shop shows about one product. It has every field
// that the spec asks for.
type Product struct {
	No, Name, Category            string
	Breadcrumb                    []string
	PriceYen                      int
	Sale                          bool
	Images, Sizes                 []string
	SizeSense                     string // empty if there are no reviews
	DescriptionTitle              string
	Description                   string
	Bullets                       []string
	Chart                         []Measurement // empty if there is no size chart
	Functions                     []Function
	Coordinated                   []Coordinated
	Keywords                      []string
	Rating                        string // empty if there are no reviews
	Recommended                   int    // percent
	Fit, Length, Quality, Comfort float64
	Reviews                       []Review
}

// Measurement is one row of the size chart, with one value per size.
type Measurement struct {
	Name   string
	Values []string
}

type Function struct{ Name, Description string }

type Coordinated struct {
	No, Name string
	PriceYen int
}

type Review struct {
	ID, Title, Body, Reviewer string
	Date                      time.Time
	Rating                    int
}

// newProduct invents product number i. Different products leave out different
// parts, because the parsers must cope with every combination.
func newProduct(i int) Product {
	p := Product{
		No:               productNo(i),
		Name:             fmt.Sprintf("テスト ロングスリーブTシャツ & タイツ %d", i),
		Category:         "メンズ ジム・トレーニング",
		Breadcrumb:       []string{"トップ", "メンズ", "ウェア・服", "トップス", "Tシャツ"},
		PriceYen:         1990 + i*10,
		Sale:             i%3 == 0,
		Images:           []string{"/images/" + productNo(i) + "_1.jpg", "/images/" + productNo(i) + "_2.jpg"},
		Sizes:            []string{"M", "O (XL)", "XO (2XL)"},
		DescriptionTitle: "快適なワークアウトに貢献する、テスト用レイヤー。",
		Description:      "これはクローラーのテスト用に作られた架空の商品です。",
		Bullets:          []string{"汗を逃がして身体をドライに保つ", "商品番号：" + productNo(i), "色：ブラック"},
		Keywords:         []string{"ウェア・服", "トップス", "Tシャツ", "長袖"},
	}

	if i%10 != 9 { // one in ten has no size chart
		p.Chart = chart(i)
	}
	if i%2 == 0 {
		p.Functions = append(p.Functions, Function{"クライマクール", "常に体をクールに保つ。"})
	}
	if i%4 == 0 {
		p.Functions = append(p.Functions, Function{"UPF50", "紫外線カット性があります。"})
	}
	for n := range i % 3 {
		p.Coordinated = append(p.Coordinated, Coordinated{
			No: fmt.Sprintf("C%04d", i+n), Name: fmt.Sprintf("テスト ロングタイツ %d", i+n), PriceYen: 2744 + n})
	}
	if i%5 != 4 { // one in five has no reviews
		addReviews(&p, i)
	}
	return p
}

func productNo(i int) string { return fmt.Sprintf("A%04d", i) }

func chart(i int) []Measurement {
	names := []string{"胸囲", "着丈"}
	if i%4 == 1 { // some products have more measurements than others
		names = append(names, "袖丈", "肩幅")
	}
	var rows []Measurement
	for r, name := range names {
		row := Measurement{Name: name}
		for c := range chartSizes {
			row.Values = append(row.Values, fmt.Sprintf("%.1fcm", 70.5-float64(r*11)+float64(c*4)))
		}
		rows = append(rows, row)
	}
	return rows
}

// chartSizes has more columns than fit on screen in the real shop.
var chartSizes = []string{"2XS", "XS", "S", "M", "L", "O (XL)", "XO (2XL)", "2XO (3XL)"}

// ChartSizes returns the size chart's columns, in order.
func (p Product) ChartSizes() []string { return chartSizes }

func addReviews(p *Product, i int) {
	count, sum := 1+i%13, 0 // up to 13 reviews, so up to 3 pages
	for n := range count {
		rating := 3 + (i+n)%3
		sum += rating
		p.Reviews = append(p.Reviews, Review{
			ID:       fmt.Sprintf("%s-%d", p.No, n+1),
			Title:    fmt.Sprintf("テストレビュー %d", n+1),
			Body:     "174cm73kgで、Lを購入しました。\n快適なフィットです。",
			Reviewer: fmt.Sprintf("tester%d", n+1),
			Date:     time.Date(2021, 9, 18, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n),
			Rating:   rating,
		})
	}
	p.Rating = strconv.FormatFloat(float64(sum)/float64(count), 'f', 1, 64)
	p.Recommended = 100 - i%4*5
	p.Fit, p.Length, p.Quality, p.Comfort = 2+float64(i%10)/10, 3.0, 4.5, 4.2
	p.SizeSense = fmt.Sprintf("%.1f / 5", p.Fit)
}

// PageData is the JSON inside the product page, in the same shape as Adidas's.
func (p Product) PageData() any {
	type m = map[string]any
	ratings := m{"overallRating": 0, "reviewCount": 0, "secondaryRatings": []m{}}
	if len(p.Reviews) > 0 {
		rating, _ := strconv.ParseFloat(p.Rating, 64)
		ratings = m{
			"overallRating": rating, "reviewCount": len(p.Reviews), "recommendationPercentage": p.Recommended,
			"secondaryRatings": []m{
				{"name": "Fit", "averageRating": p.Fit}, {"name": "Length", "averageRating": p.Length},
				{"name": "Comfort", "averageRating": p.Comfort}, {"name": "Quality", "averageRating": p.Quality},
			},
		}
	}
	state := m{"ratingsReviews": m{"ratings": m{"value": m{"right": ratings}}}}
	return m{"props": m{"pageProps": m{"initialState": state}}}
}

// Stars is how full each of the five stars is, in percent.
func (r Review) Stars() []int {
	stars := make([]int, 5)
	for i := range min(r.Rating, 5) {
		stars[i] = 100
	}
	return stars
}

// yen formats 3072 as ¥3,072.
func yen(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return "¥" + s
}
