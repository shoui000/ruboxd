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

// noticeDays is how long a notice is shown after it is published. Dates in the
// title do not shorten it: they may be a start, an end or a single day, and
// hiding a notice that still matters is worse than showing an old one.
const noticeDays = 30

// maxNoticeTitle bounds a title, in characters: it goes on the Today page.
const maxNoticeTitle = 200

// otherCampus matches the campuses this app is not for, in folded text.
const otherCampus = `(?:maruipe|alegre|sao mateus|jeronimo monteiro)\b`

// titleCampus is the campus part of a menu title, folded by foldKey.
const titleCampus = `\s*[-–]?\s*\(?(?:goiabeiras|maruipe)(?:(?: e |/)(?:goiabeiras|maruipe))?\)?`

var (
	otherCampusRe = regexp.MustCompile(`\b` + otherCampus)
	// Even when it names another campus, a title is about Goiabeiras too if
	// that campus is the exception ("RUs fecham em 23/12, exceto Alegre") or
	// if it speaks of the RUs, plural, without saying which.
	exceptionRe = regexp.MustCompile(`\b(?:(?:exceto|salvo|excecao)\b(?:\W+\w+){0,3}?|menos(?: (?:[ao]s?|d[aeo]s?|n[ao]s?|em|rus?|campus|campi|unidades?|restaurantes?))*)\W+` + otherCampus)
	everyRURe   = regexp.MustCompile(`\b(?:rus|campi|unidades|restaurantes)\b`)
	otherRUsRe  = regexp.MustCompile(`\b(?:rus|campi|unidades|restaurantes)(?: universitarios)?(?:[ (:–-]+(?:d[aeo]s?|n[ao]s?|em|campus|campi|interior|sul|norte))*[ (:–-]+` + otherCampus)
	// menuTitleRe matches the title of a menu, with nothing else to say:
	// "Almoço (Goiabeiras e Maruipe) - 21/12/26". A mistyped meal ("Amoço")
	// counts if the campus and the date are there.
	menuTitleRe = regexp.MustCompile(`^(?:(?:desjejum|almoco|jantar)(?: especial)?(?: d[eo] [^\s(\d]+)?(?:` + titleCampus + `)?\s*[-–:]?\s*[\d/.-]*(?:\s*[-–(]?\s*(?:retificad|corrigid|atualizad|alterad)[ao]\)?)?|(?:al?m|al\S*co|jan?t|ja\S*tar|des?j)\S*` + titleCampus + `\s*[-–:]?\s*\d[\d/.]*)$`)
)

// newNotice builds the notice of an RSS item. ok is false for a post about
// other campuses only (judged by the title: the text of a general notice
// names every campus), without a date or title, or that links outside the RU
// site.
func newNotice(title, link, pubDate string) (n Notice, ok bool) {
	key := foldKey(title)
	if key == "" || !aboutGoiabeiras(key) {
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
	last := published.In(saoPaulo).AddDate(0, 0, noticeDays).Format(time.DateOnly)
	return Notice{Title: title, URL: u.String(), Published: published, LastDay: last}, true
}

// aboutGoiabeiras tells whether a folded title may concern Goiabeiras.
func aboutGoiabeiras(key string) bool {
	return !otherCampusRe.MatchString(key) || strings.Contains(key, "goiabeiras") ||
		exceptionRe.MatchString(key) || everyRURe.MatchString(otherRUsRe.ReplaceAllString(key, ""))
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
