package parse

import (
	"slices"
	"testing"
)

func TestLinks(t *testing.T) {
	got, err := Links([]byte(`<a href="/products/A1">A</a> <a href="?page=2">next</a>
		<a href="https://other.example/x">other</a> <a href="http://[bad">bad</a> <a name="top">none</a>
		<a href="/s?a=1&amp;b=2">escaped</a>`), "http://shop/men?page=1")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"http://shop/products/A1", "http://shop/men?page=2",
		"https://other.example/x", "http://shop/s?a=1&b=2"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
