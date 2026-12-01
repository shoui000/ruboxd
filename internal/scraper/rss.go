package scraper

import (
	"encoding/xml"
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
// (e.g. "Funcionamento do desjejum…"). Items that are not a Goiabeiras meal,
// that have no date, or whose body has neither dishes nor a notice (an empty
// or summary-only description) come back in skipped, for the caller to log;
// they are not errors, so one bad item never blocks the rest of the week.
// A cancelled meal is read from its day page, where it shows up as a menu
// with a notice. Each item's description holds the same HTML body as the day page.
func ParseRSS(r io.Reader) (menus []Menu, skipped []string, err error) {
	var doc rssDoc
	dec := xml.NewDecoder(r)
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	dec.CharsetReader = charset.NewReaderLabel
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, fmt.Errorf("parse rss: %w", err)
	}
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
				skipped = append(skipped, title)
				continue
			}
		}
		items, notice, unknown := ParseBody(body.Find(".field-name-body"))
		if len(items) == 0 && notice == "" {
			skipped = append(skipped, title)
			continue
		}
		menus = append(menus, Menu{Date: date, Kind: kind, Items: items, Notice: notice, Unknown: unknown})
	}
	return menus, skipped, nil
}
