package scraper

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

type rssDoc struct {
	Items []struct {
		Title       string `xml:"title"`
		Description string `xml:"description"`
	} `xml:"channel>item"`
}

// ParseRSS reads https://ru.ufes.br/rss.xml. The feed mixes menus with news
// (e.g. "Funcionamento do desjejum…"); items whose title is not a meal are
// skipped. Each item's description holds the same HTML body as the day page.
func ParseRSS(r io.Reader) ([]Menu, error) {
	var doc rssDoc
	dec := xml.NewDecoder(r)
	dec.Strict = false
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse rss: %w", err)
	}
	var menus []Menu
	for _, it := range doc.Items {
		kind, date, err := ParseTitle(it.Title)
		if err != nil {
			continue // not a menu
		}
		body, err := goquery.NewDocumentFromReader(strings.NewReader(it.Description))
		if err != nil {
			return nil, fmt.Errorf("parse rss item %q: %w", it.Title, err)
		}
		if c, ok := body.Find(".field-name-field-data [content]").Attr("content"); ok && len(c) >= 10 {
			date = c[:10]
		}
		items, notice, unknown := ParseBody(body.Find(".field-name-body"))
		menus = append(menus, Menu{Date: date, Kind: kind, Items: items, Notice: notice, Unknown: unknown})
	}
	return menus, nil
}
