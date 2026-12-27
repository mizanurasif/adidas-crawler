package fetch

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// SavedPage is a product page that somebody saved from a browser.
type SavedPage struct {
	ProductNo string // the file name, like HB9386 for HB9386.html
	Body      []byte
}

// ReadSaved reads every .html file in the folder, in order of their names.
func ReadSaved(dir string) ([]SavedPage, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.html"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("there are no .html files in %s", dir)
	}

	var pages []SavedPage
	var errs []error
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		no := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		pages = append(pages, SavedPage{ProductNo: no, Body: body})
	}
	return pages, errors.Join(errs...)
}

// Page returns the saved page as if it had just been downloaded from address.
func (p SavedPage) Page(address string) Page {
	return Page{StatusCode: http.StatusOK, FinalURL: address, Body: p.Body}
}
