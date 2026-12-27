package parse

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// These match the pages of www.adidas.jp saved in December 2026.
//
// The site marks most parts with data-auto-id or data-testid. Where it doesn't,
// we match the start of the class name. The end, like "__zFrZJ", is generated
// and changes when the site is rebuilt.
const (
	nameSelector       = `h1[data-auto-id="product-title"]`
	categorySelector   = `[data-auto-id="product-category"]`
	breadcrumbSelector = `[data-auto-id="breadcrumbs-desktop"] a[href]` // the "back" link has no href
	priceSelector      = `[data-testid="price-component"]`
	imageSelector      = `[data-testid="pdp-gallery-picture"] img`
	sizeSelector       = `[data-auto-id="size-selector"] button:not([class*="size--unavailable"])`

	descriptionTitleSelector = `[data-testid="product-purpose-summary"]`
	descriptionSelector      = `[class*="description_text-content"] p`
	bulletSelector           = `[data-auto-id="specifications-section"] li`

	coordinatedSelector     = `[id="gl-carousel-native-product-carousel-complete-the-look-recs-content"] > li`
	coordinatedNameSelector = "h4"

	// The spec shows these two, but none of the pages we saved has them. They
	// are kept in case other pages do.
	keywordSelector  = ".itemTagsPosition .category_link .inner a"
	functionSelector = ".functions .function"
)

// The yen sign and the number after it, like "¥3,072".
// Japanese pages use two different yen signs, so we accept both.
var yenPrice = regexp.MustCompile(`[¥￥] *([0-9,]+)`)

// ProductPage reads a product page. pageURL is the address of the page. We need
// it to turn short links like "/images/1.jpg" into full ones.
func ProductPage(doc *goquery.Document, pageURL string) (Product, error) {
	base, err := url.Parse(pageURL)
	if err != nil {
		return Product{}, fmt.Errorf("page address: %w", err)
	}

	p := Product{
		Name:             text(doc.Find(nameSelector).First()),
		Category:         text(doc.Find(categorySelector).First()),
		Breadcrumb:       textList(doc.Find(breadcrumbSelector)),
		PriceText:        spacedText(doc.Find(priceSelector).First()),
		AvailableSizes:   textList(doc.Find(sizeSelector)),
		DescriptionTitle: text(doc.Find(descriptionTitleSelector).First()),
		Description:      strings.Join(textList(doc.Find(descriptionSelector)), "\n"),
		Bullets:          textList(doc.Find(bulletSelector)),
		Keywords:         textList(doc.Find(keywordSelector)),
	}
	p.PriceYen, p.HasPrice = readPrice(p.PriceText)

	// The fit slider goes from too small (1) to too big (5).
	if fit := Summary(doc).Fit; fit.Found {
		p.SizeSense = strconv.FormatFloat(fit.Value, 'f', 1, 64) + " / 5"
	}

	// Some parts are missing if the page was saved before it had fully loaded.
	// The data inside the page still has them.
	saved := readPageData(doc).product(productNoFromURL(pageURL))
	description := saved.Description
	if p.Description == "" {
		p.Description = strings.Join(strings.Fields(description.Text), " ")
	}
	if len(p.Bullets) == 0 {
		p.Bullets = description.Bullets
	}

	// Every product has a name. If we can't find it, this is not a product page
	// or the design has changed. Then the other fields would be wrong too.
	if p.Name == "" {
		return Product{}, errors.New("no product name on the page")
	}

	// The page loads most pictures only when they come into view, and shows a
	// placeholder until then. The data inside the page lists all of them.
	p.ImageURLs = saved.imageURLs()
	if len(p.ImageURLs) == 0 {
		doc.Find(imageSelector).Each(func(_ int, img *goquery.Selection) {
			address := fullURL(base, img.AttrOr("src", ""))
			if address != "" && !slices.Contains(p.ImageURLs, address) {
				p.ImageURLs = append(p.ImageURLs, address)
			}
		})
	}

	doc.Find(coordinatedSelector).Each(func(_ int, item *goquery.Selection) {
		p.Coordinated = append(p.Coordinated, readCoordinated(item, base))
	})

	doc.Find(functionSelector).Each(func(_ int, box *goquery.Selection) {
		p.Functions = append(p.Functions, SpecialFunction{
			Name:        text(box.Find("h3").First()),
			Description: text(box.Find("p").First()),
		})
	})

	return p, nil
}

// readCoordinated reads one item of the "complete the coordination" part.
func readCoordinated(item *goquery.Selection, base *url.URL) CoordinatedProduct {
	c := CoordinatedProduct{
		Name:      text(item.Find(coordinatedNameSelector).First()),
		PriceText: spacedText(item.Find(priceSelector).First()),
		ImageURL:  fullURL(base, item.Find("img").AttrOr("src", "")),
		URL:       withoutQuery(fullURL(base, item.Find("a").AttrOr("href", ""))),
	}
	c.PriceYen, c.HasPrice = readPrice(c.PriceText)
	c.ProductNo = productNoFromURL(c.URL)
	return c
}

// productNoFromURL takes the last part of the address, without ".html".
// Both "/products/HB9386" and "/-/HB9386.html" give "HB9386".
func productNoFromURL(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Path == "" {
		return ""
	}
	return strings.TrimSuffix(path.Base(u.Path), ".html")
}

// readPrice finds the number in a text like "¥3,072(税込)".
// It returns false if there is no price in the text.
func readPrice(priceText string) (int, bool) {
	parts := yenPrice.FindStringSubmatch(priceText)
	if parts == nil {
		return 0, false
	}
	yen, err := strconv.Atoi(strings.ReplaceAll(parts[1], ",", ""))
	if err != nil {
		return 0, false
	}
	return yen, true
}

// fullURL turns a link from the page into a full address.
// It returns "" if the link is missing or broken, or if it is a placeholder
// picture, which starts with "data:".
func fullURL(base *url.URL, link string) string {
	if link == "" || strings.HasPrefix(link, "data:") {
		return ""
	}
	u, err := base.Parse(link)
	if err != nil {
		return ""
	}
	return u.String()
}

// withoutQuery removes what comes after "?". On links to products it only says
// where the visitor clicked.
func withoutQuery(address string) string {
	address, _, _ = strings.Cut(address, "?")
	return address
}

// text returns the text inside an element. HTML often has line breaks and many
// spaces between words, so we replace each group of them with one space.
func text(s *goquery.Selection) string {
	return strings.Join(strings.Fields(s.Text()), " ")
}

// spacedText is like text, but puts a space between neighbouring elements too.
// It gives "セール価格 ¥7,744 ¥9,680", where text gives "セール価格¥7,744¥9,680".
func spacedText(s *goquery.Selection) string {
	var parts []string
	var collect func(*goquery.Selection)
	collect = func(s *goquery.Selection) {
		s.Contents().Each(func(_ int, child *goquery.Selection) {
			if goquery.NodeName(child) == "#text" {
				parts = append(parts, strings.Fields(child.Text())...)
			} else {
				collect(child)
			}
		})
	}
	collect(s)
	return strings.Join(parts, " ")
}

// textList returns the text of each element, without the empty ones.
func textList(s *goquery.Selection) []string {
	var list []string
	s.Each(func(_ int, element *goquery.Selection) {
		t := text(element)
		if t != "" {
			list = append(list, t)
		}
	})
	return list
}
