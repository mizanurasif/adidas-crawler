package parse

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// These match our fake shop. Change them when we see the real Adidas page.
const (
	nameSelector       = "h1.name"
	categorySelector   = ".category"
	breadcrumbSelector = ".breadcrumb a"
	priceSelector      = ".price"
	imageSelector      = ".images img"
	sizeSelector       = ".sizes li"
	sizeSenseSelector  = ".sizeSense img"

	descriptionTitleSelector = ".description h2"
	descriptionSelector      = ".description p"
	bulletSelector           = ".description li"
	keywordSelector          = ".itemTagsPosition .category_link .inner a"

	coordinatedSelector      = ".coordinated .item"
	coordinatedNameSelector  = ".itemName"
	coordinatedPriceSelector = ".itemPrice"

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
		PriceText:        text(doc.Find(priceSelector).First()),
		AvailableSizes:   textList(doc.Find(sizeSelector)),
		SizeSense:        doc.Find(sizeSenseSelector).AttrOr("title", ""),
		DescriptionTitle: text(doc.Find(descriptionTitleSelector).First()),
		Description:      strings.Join(textList(doc.Find(descriptionSelector)), "\n"),
		Bullets:          textList(doc.Find(bulletSelector)),
		Keywords:         textList(doc.Find(keywordSelector)),
	}
	p.PriceYen, p.HasPrice = readPrice(p.PriceText)

	// Every product has a name. If we can't find it, this is not a product page
	// or the design has changed. Then the other fields would be wrong too.
	if p.Name == "" {
		return Product{}, errors.New("no product name on the page")
	}

	doc.Find(imageSelector).Each(func(_ int, img *goquery.Selection) {
		address := fullURL(base, img.AttrOr("src", ""))
		if address != "" {
			p.ImageURLs = append(p.ImageURLs, address)
		}
	})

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
		PriceText: text(item.Find(coordinatedPriceSelector).First()),
		ImageURL:  fullURL(base, item.Find("img").AttrOr("src", "")),
		URL:       fullURL(base, item.Find("a").AttrOr("href", "")),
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
// It returns "" if the link is missing or broken.
func fullURL(base *url.URL, link string) string {
	if link == "" {
		return ""
	}
	u, err := base.Parse(link)
	if err != nil {
		return ""
	}
	return u.String()
}

// text returns the text inside an element. HTML often has line breaks and many
// spaces between words, so we replace each group of them with one space.
func text(s *goquery.Selection) string {
	return strings.Join(strings.Fields(s.Text()), " ")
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
