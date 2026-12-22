package scraper

import (
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Notice is a post of the RU site that is not a menu, such as "RU … horário
// especial de recesso".
type Notice struct {
	Title     string
	URL       string // on the RU site, https
	Published time.Time
	LastDay   string // YYYY-MM-DD, America/Sao_Paulo: the last day to show it
}

// noticeDays is how long a notice is shown after it is published.
const noticeDays = 30

// maxNoticeTitle bounds a title, in characters: it goes on the Today page.
const maxNoticeTitle = 200

var (
	otherCampusRe = regexp.MustCompile(`\b(maruipe|alegre|sao mateus|jeronimo monteiro)\b`)
	// openEndedRe matches a title whose date is when something starts.
	openEndedRe = regexp.MustCompile(`\b(a partir|desde)\b`)
)

// newNotice builds the notice of an RSS item. ok is false for a post about
// other campuses only (judged by the title: the text of a general notice
// names every campus), without a date or title, or that links outside the RU
// site.
func newNotice(title, link, pubDate string) (n Notice, ok bool) {
	key := foldKey(title)
	if key == "" || otherCampusRe.MatchString(key) && !strings.Contains(key, "goiabeiras") {
		return Notice{}, false
	}
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host != "ru.ufes.br" {
		return Notice{}, false
	}
	u.Scheme = "https"
	published, ok := parsePubDate(pubDate)
	if !ok {
		return Notice{}, false
	}
	if r := []rune(title); len(r) > maxNoticeTitle {
		title = strings.TrimSpace(string(r[:maxNoticeTitle-1])) + "…"
	}
	return Notice{Title: title, URL: u.String(), Published: published, LastDay: lastDay(key, published)}, true
}

// lastDay is noticeDays after the notice was published or, when the title
// says the day it is about ("Funcionamento do desjejum … em 30/11/26"), that
// day, if sooner.
func lastDay(titleKey string, published time.Time) string {
	first := published.In(saoPaulo).Format(time.DateOnly)
	last := published.In(saoPaulo).AddDate(0, 0, noticeDays).Format(time.DateOnly)
	if openEndedRe.MatchString(titleKey) {
		return last
	}
	about := ""
	for _, m := range titleDate.FindAllStringSubmatch(titleKey, -1) {
		about = max(about, dateOf(m))
	}
	if about >= first { // also false for no date
		return min(about, last)
	}
	return last
}

// parsePubDate reads an RSS pubDate ("Mon, 21 Dec 2026 14:42:03 +0000").
func parsePubDate(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC1123Z, time.RFC1123} {
		if t, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}
