package parse

import (
	"bytes"
	"fmt"
	"io"
	"net/url"

	"github.com/PuerkitoBio/goquery"
)

// Links returns the full address of every link on a page. It doesn't judge
// them: config.Rules decides which are products, next pages or neither. So it
// keeps working when the page's design changes.
func Links(body []byte, pageURL string) ([]string, error) {
	base, err := url.Parse(pageURL)
	if err != nil {
		return nil, fmt.Errorf("page address: %w", err)
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("read HTML: %w", err)
	}

	var links []string
	doc.Find("a[href]").Each(func(_ int, a *goquery.Selection) {
		if u, err := base.Parse(a.AttrOr("href", "")); err == nil {
			links = append(links, u.String())
		}
	})
	return links, nil
}

// Address returns the page's own address, which it names in its canonical link.
// It is empty if the page doesn't say.
func Address(page io.Reader) (string, error) {
	doc, err := goquery.NewDocumentFromReader(page)
	if err != nil {
		return "", fmt.Errorf("read HTML: %w", err)
	}
	return doc.Find(`link[rel="canonical"]`).AttrOr("href", ""), nil
}
