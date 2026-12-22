package scraper

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html/charset"
)

type rssDoc struct {
	Items []struct {
		Title       string `xml:"title"`
		Description string `xml:"description"`
		Link        string `xml:"link"`
		PubDate     string `xml:"pubDate"`
	} `xml:"channel>item"`
}

// Feed is what the RSS feed holds.
type Feed struct {
	Menus []Menu
	// Skipped has the titles of the items that are not a menu to import, for
	// the caller to log. Notices are there too.
	Skipped []string
	Notices []Notice
	// Oldest is when the oldest item was published: how far back the feed
	// goes. Zero when no item has a date.
	Oldest time.Time
}

// ParseRSS reads https://ru.ufes.br/rss.xml. The feed mixes menus with news
// (e.g. "Funcionamento do desjejum…"). Items that are not a Goiabeiras meal,
// that have no date, or whose body has neither dishes nor a notice (an empty
// or summary-only description) come back in Skipped, for the caller to log;
// they are not errors, so one bad item never blocks the rest of the week.
// A cancelled meal is read from its day page, where it shows up as a menu
// with a notice. Posts that are not a menu and may concern Goiabeiras come
// back in Notices as well. Each item's description holds the same HTML body
// as the day page.
func ParseRSS(r io.Reader) (Feed, error) {
	var feed Feed
	var doc rssDoc
	dec := xml.NewDecoder(r)
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	dec.CharsetReader = charset.NewReaderLabel
	if err := dec.Decode(&doc); err != nil {
		return Feed{}, fmt.Errorf("parse rss: %w", err)
	}
	for _, it := range doc.Items {
		title := cleanSpace(it.Title)
		if t, ok := parsePubDate(it.PubDate); ok && (feed.Oldest.IsZero() || t.Before(feed.Oldest)) {
			feed.Oldest = t
		}
		kind, err := parseKind(title)
		if err != nil {
			if errors.Is(err, ErrNotMeal) {
				if n, ok := newNotice(title, it.Link, it.PubDate); ok {
					feed.Notices = append(feed.Notices, n)
				}
			}
			feed.Skipped = append(feed.Skipped, title)
			continue
		}
		body, err := goquery.NewDocumentFromReader(strings.NewReader(it.Description))
		if err != nil {
			return Feed{}, fmt.Errorf("parse rss item %q: %w", title, err)
		}
		items, notice, unknown := ParseBody(body.Find(".field-name-body"))
		// The machine-readable date wins over the title text.
		date := contentDate(body.Find(".field-name-field-data"))
		if date == "" {
			if _, date, err = ParseTitle(title); err != nil {
				// "Jantar suspenso durante o recesso" is not a menu. Without a
				// text it may be a menu with a mistyped date.
				if n, ok := newNotice(title, it.Link, it.PubDate); ok && len(items) == 0 && notice != "" {
					feed.Notices = append(feed.Notices, n)
				}
				feed.Skipped = append(feed.Skipped, title)
				continue
			}
		}
		if len(items) == 0 && notice == "" {
			feed.Skipped = append(feed.Skipped, title)
			continue
		}
		feed.Menus = append(feed.Menus, Menu{Date: date, Kind: kind, Items: items, Notice: notice, Unknown: unknown})
	}
	return feed, nil
}
