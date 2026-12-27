// Package parse turns saved pages into data. This file defines the types the parsers return.
package parse

import "time"

// SizeValue is one cell of the size chart.
// For example: the chest of size M is 82.5cm.
type SizeValue struct {
	Measurement string // like "胸囲" (chest)
	Size        string // like "M"
	Text        string // what the page shows, like "82.5cm"

	// Number and Unit are Text split in two, like 82.5 and "cm".
	// Some cells are not one simple number, like "70-75cm".
	// Then HasNumber is false and we only keep the Text.
	HasNumber bool
	Number    float64
	Unit      string

	// Where the cell was in the chart. Both start from 1.
	Row    int
	Column int
}

// Product is what one product page shows, except the size chart and the reviews.
// A field stays empty if the page doesn't show it.
type Product struct {
	Name       string
	Category   string   // the small line above the name
	Breadcrumb []string // the path at the top of the page, like トップ, メンズ, Tシャツ

	PriceText string // what the page shows, like "¥3,072(税込) セール価格"
	HasPrice  bool   // false if we found no number in PriceText
	PriceYen  int    // like 3072

	ImageURLs      []string
	AvailableSizes []string
	SizeSense      string // small or big fit, like "2.6 / 5"

	DescriptionTitle string
	Description      string
	Bullets          []string // the list next to the description
	Keywords         []string // the tags at the bottom of the page

	Coordinated []CoordinatedProduct
	Functions   []SpecialFunction
}

// CoordinatedProduct is an item the shop suggests wearing with the product.
type CoordinatedProduct struct {
	ProductNo string
	Name      string
	PriceText string
	HasPrice  bool
	PriceYen  int
	ImageURL  string
	URL       string
}

// SpecialFunction is something like CLIMACOOL or UPF50.
type SpecialFunction struct {
	Name        string
	Description string
}

// Number is a number that may be missing on the page.
// Found tells a missing number apart from a real 0.
type Number struct {
	Found bool
	Value float64
}

// ReviewSummary is the box with the average scores on the product page.
// If the product has no reviews, nothing in it is Found.
type ReviewSummary struct {
	Rating             Number // average stars, like 4.4
	Count              Number // how many reviews there are
	RecommendedPercent Number // like 95

	// Each of these is a score up to 5.
	Fit     Number
	Length  Number
	Quality Number
	Comfort Number
}

// Review is what one customer wrote.
type Review struct {
	ID         string
	Date       time.Time // use Date.IsZero() to check if it is missing
	Rating     Number
	Title      string
	Body       string
	ReviewerID string
}
