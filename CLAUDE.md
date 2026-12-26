# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Status

No crawler code exists yet. `main.go` is the unmodified GoLand starter template and can be replaced outright. There are no dependencies and no tests. Update this file with the real architecture once it exists.

## Commands

```sh
go run .
go build ./...
go vet ./...
go test ./...
go test -run '^TestName$' ./path/to/pkg   # single test
```

`go vet` and `go test` currently fail on the template's `fmt.Println` call with a `%s` directive (`main.go:13`). This goes away when the template is replaced.

## What is being built

The spec is `EN202402- Lazuli test 2026.pdf`, a take-home backend test from Lazuli marked CONFIDENTIAL. The requirements are red boxes drawn over page screenshots, so text extraction alone loses what each label points at: render the pages as images when a field is ambiguous.

Crawl 200-300 product detail pages (no more) from the men's section of the Adidas Japan store and write them to a spreadsheet. The deliverables are the spreadsheet and the code. How the spreadsheet is organized is explicitly part of the assessment.

- Listing: `https://shop.adidas.jp/men/`
- Product page: `https://shop.adidas.jp/products/<product number>/`, e.g. `HB9386`

### Fields required per product

- **Basics:** product page URL, breadcrumb, category (the line above the product name, separate from the breadcrumb), product name, price, image URLs, available sizes, sense of the size (the small-to-large fit slider)
- **Coordinated products** (0..n): name, price, product number, image URL, product page URL
- **Description:** title, general description, itemized bullet list
- **Size chart (サイズ表):** called "the most needed info in this TEST". Every measurement row (chest, back length, and any others present) for every size, kept as an ordered sequence. Rows and sizes vary by product, and the chart scrolls horizontally on the page, so don't stop at the visible columns.
- **Special functions** (0..n, if any): name and description, e.g. CLIMACOOL, UPF50
- **Review summary:** rating, number of reviews, recommended rate, plus a rating for each of fit, length, quality and comfort
- **Individual reviews** (0..n): date, rating, title, description, reviewer ID
- **Keywords:** the tag cloud at the bottom of the page, all in one column, comma-separated

"Other recommended products" and "People who bought this also bought" appear in the screenshots but are not marked as required.

### Site details visible in the spec

The screenshots contain reviews dated 2021, so check these against the live site before relying on them:

- Reviews are served by Bazaarvoice (`adidasjp.ugc.bazaarvoice.com/7896-ja_jp/...`), not by the product page itself.
- The fit, length, quality and comfort ratings are slider images. The number is in the `title`/`alt` attribute of the `img` inside `.BVRRRatingRadioImage`, e.g. `2.6 / 5`.
- Keywords are the `a` elements under `.itemTagsPosition .category_link .inner`. The `css-*` class names look auto-generated, so avoid them as selectors.
- Page content is in Japanese, so the output must preserve UTF-8.
