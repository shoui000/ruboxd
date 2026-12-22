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
	// noticeDateRe finds dates in a title, also without the year.
	noticeDateRe = regexp.MustCompile(`\b(\d{1,2})/(\d{1,2})(?:/(\d{4}|\d{2}))?\b`)
	// startsRe and untilRe match the text before a date: is it when something
	// starts ("a partir de", "reabre em"), or the end of a period ("até")?
	startsRe = regexp.MustCompile(`\b(a partir|desde)( (de|do|da|o|dia))*$|\b(inici|comec|reab|retorn|volta|novos? horarios?\b)`)
	untilRe  = regexp.MustCompile(`(\b(ate|a|ao)( (o|dia))*|[-–])$`)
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
// says the day it is about ("Funcionamento do desjejum … em 30/11/26") or the
// last day of a period, that day, if sooner. When in doubt the notice stays:
// hiding one that still matters is worse than showing an old one.
func lastDay(titleKey string, published time.Time) string {
	local := published.In(saoPaulo)
	first, last := local.Format(time.DateOnly), local.AddDate(0, 0, noticeDays).Format(time.DateOnly)
	about, before := "", ""
	for _, m := range noticeDateRe.FindAllStringSubmatchIndex(titleKey, -1) {
		year := ""
		if m[6] >= 0 {
			year = titleKey[m[6]:m[7]]
		}
		if d := noticeDate(titleKey[m[2]:m[3]], titleKey[m[4]:m[5]], year, local); d > about {
			about, before = d, strings.TrimSpace(titleKey[:m[0]])
		}
	}
	if about < first || !untilRe.MatchString(before) && startsRe.MatchString(before) { // also no date
		return last
	}
	return min(about, last)
}

// noticeDate returns a date of a title as YYYY-MM-DD, or "" if there is no
// such day. Without a year it is the one of the publication, or the next one
// when that would be long past ("08/01" in a notice of December).
func noticeDate(day, month, year string, published time.Time) string {
	if year != "" {
		return dateOf([]string{"", day, month, year})
	}
	d := dateOf([]string{"", day, month, published.Format("2006")})
	if d != "" && d < published.AddDate(0, -6, 0).Format(time.DateOnly) {
		d = dateOf([]string{"", day, month, published.AddDate(1, 0, 0).Format("2006")})
	}
	return d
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
