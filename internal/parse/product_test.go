package parse

import (
	"slices"
	"strings"
	"testing"

	"adidas-crawler/internal/fakesite"
)

// Read 20 fake products and compare every field with the original.
func TestProductPageOfFakeShop(t *testing.T) {
	shop := fakesite.New(20, fakesite.Faults{})
	for _, want := range shop.Products() {
		got, err := ProductPage(fakePage(t, shop, "/products/"+want.No), "http://shop/products/"+want.No)
		if err != nil {
			t.Fatal(err)
		}

		checkText(t, want.No, "name", got.Name, want.Name)
		checkText(t, want.No, "category", got.Category, want.Category)
		checkText(t, want.No, "size sense", got.SizeSense, want.SizeSense)
		checkText(t, want.No, "description title", got.DescriptionTitle, want.DescriptionTitle)
		checkText(t, want.No, "description", got.Description, want.Description)

		checkList(t, want.No, "breadcrumb", got.Breadcrumb, want.Breadcrumb)
		checkList(t, want.No, "sizes", got.AvailableSizes, want.Sizes)
		checkList(t, want.No, "bullets", got.Bullets, want.Bullets)
		checkList(t, want.No, "keywords", got.Keywords, want.Keywords)

		var images []string
		for _, image := range want.Images {
			images = append(images, "http://shop"+image)
		}
		checkList(t, want.No, "images", got.ImageURLs, images)

		if !got.HasPrice || got.PriceYen != want.PriceYen {
			t.Errorf("%s: got price %d, want %d", want.No, got.PriceYen, want.PriceYen)
		}
		if strings.Contains(got.PriceText, "セール価格") != want.Sale {
			t.Errorf("%s: got price text %q, sale should be %v", want.No, got.PriceText, want.Sale)
		}

		if len(got.Functions) != len(want.Functions) {
			t.Fatalf("%s: got %d functions, want %d", want.No, len(got.Functions), len(want.Functions))
		}
		for i, f := range want.Functions {
			checkText(t, want.No, "function name", got.Functions[i].Name, f.Name)
			checkText(t, want.No, "function description", got.Functions[i].Description, f.Description)
		}

		if len(got.Coordinated) != len(want.Coordinated) {
			t.Fatalf("%s: got %d coordinated, want %d", want.No, len(got.Coordinated), len(want.Coordinated))
		}
		for i, c := range want.Coordinated {
			item := got.Coordinated[i]
			checkText(t, want.No, "coordinated number", item.ProductNo, c.No)
			checkText(t, want.No, "coordinated name", item.Name, c.Name)
			checkText(t, want.No, "coordinated image", item.ImageURL, "http://shop/images/"+c.No+".jpg")
			checkText(t, want.No, "coordinated URL", item.URL, "http://shop/products/"+c.No)
			if item.PriceYen != c.PriceYen {
				t.Errorf("%s: got coordinated price %d, want %d", want.No, item.PriceYen, c.PriceYen)
			}
		}
	}
}

func checkText(t *testing.T, product, field, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %s %q, want %q", product, field, got, want)
	}
}

func checkList(t *testing.T, product, field string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %s %q, want %q", product, field, got, want)
	}
}

func TestProductPageWithOnlyAName(t *testing.T) {
	got, err := ProductPage(readHTML(t, `<h1 class="name">
		Tシャツ
		ブラック </h1>`), "http://shop/products/A1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Tシャツ ブラック" {
		t.Errorf("got name %q", got.Name)
	}
	if got.HasPrice || len(got.ImageURLs) != 0 || len(got.Coordinated) != 0 {
		t.Errorf("fields that are not on the page should stay empty, got %+v", got)
	}
}

func TestProductPageWithoutANameIsAnError(t *testing.T) {
	if _, err := ProductPage(readHTML(t, "<h1>ホーム</h1>"), "http://shop/"); err == nil {
		t.Error("want an error, because this is not a product page")
	}
}

func TestReadPrice(t *testing.T) {
	tests := []struct {
		text string
		yen  int
		ok   bool
	}{
		{"¥3,072(税込) セール価格", 3072, true},
		{"￥ 990", 990, true},
		{"¥1,234,567", 1234567, true},
		{"販売終了", 0, false},
		{"", 0, false},
	}
	for _, test := range tests {
		yen, ok := readPrice(test.text)
		if yen != test.yen || ok != test.ok {
			t.Errorf("%q: got %d %v, want %d %v", test.text, yen, ok, test.yen, test.ok)
		}
	}
}

func TestProductNoFromURL(t *testing.T) {
	tests := map[string]string{
		"https://shop.adidas.jp/products/HB9386/":        "HB9386",
		"https://www.adidas.jp/-/HB9386.html?color=blue": "HB9386",
		"": "",
	}
	for address, want := range tests {
		if got := productNoFromURL(address); got != want {
			t.Errorf("%q: got %q, want %q", address, got, want)
		}
	}
}
