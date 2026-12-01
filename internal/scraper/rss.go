package scraper

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html/charset"
)

type rssDoc struct {
	Items []struct {
		Title       string `xml:"title"`
		Description string `xml:"description"`
	} `xml:"channel>item"`
}

// ParseRSS reads https://ru.ufes.br/rss.xml. The feed mixes menus with news
// (e.g. "Funcionamento do desjejum…"); items whose title is not a Goiabeiras
// meal come back in skipped, for the caller to log. A cancelled meal is read
// from its day page, where it shows up as a menu with a notice.
// Each item's description holds the same HTML body as the day page.
func ParseRSS(r io.Reader) (menus []Menu, skipped []string, err error) {
	var doc rssDoc
	dec := xml.NewDecoder(r)
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	dec.CharsetReader = charset.NewReaderLabel
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, fmt.Errorf("parse rss: %w", err)
	}
	var errs []error
	for _, it := range doc.Items {
		title := cleanSpace(it.Title)
		kind, err := parseKind(title)
		if err != nil {
			skipped = append(skipped, title)
			continue
		}
		body, err := goquery.NewDocumentFromReader(strings.NewReader(it.Description))
		if err != nil {
			return nil, nil, fmt.Errorf("parse rss item %q: %w", title, err)
		}
		// The machine-readable date wins over the title text.
		date := contentDate(body.Find(".field-name-field-data"))
		if date == "" {
			if _, date, err = ParseTitle(title); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		items, notice, unknown := ParseBody(body.Find(".field-name-body"))
		menus = append(menus, Menu{Date: date, Kind: kind, Items: items, Notice: notice, Unknown: unknown})
	}
	if err := errors.Join(errs...); err != nil {
		return menus, skipped, fmt.Errorf("parse rss: %w", err)
	}
	return menus, skipped, nil
}
