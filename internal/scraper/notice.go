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

// otherCampus matches the campuses this app is not for, in folded text, also
// by the acronyms of their centers.
const otherCampus = `(?:maruipe|alegre|sao mateus|jeronimo monteiro|ceunes|ccae|ccens|ccs)\b`

// titleCampus is the campus part of a menu title, folded by foldKey.
const titleCampus = `\s*[-–]?\s*\(?(?:goiabeiras|maruipe)(?:(?: e |/)(?:goiabeiras|maruipe))?\)?`

var (
	// "Alegre" is also a plain word: "Um Natal mais alegre no RU".
	otherCampusRe = regexp.MustCompile(`\b(?:maruipe|sao mateus|jeronimo monteiro|ceunes|ccae|ccens|ccs)\b|(?:^|\b(?:d[eo]|em|ufes|campus|campi|rus?|unidades?|restaurantes?|universitarios?|exceto|salvo|menos|excecao|inclusive) |[(:,;/–-] ?)alegre\b`)
	// Even when it names another campus, a title is about Goiabeiras too if
	// that campus is the exception ("RUs fecham em 23/12, exceto Alegre") or
	// if it speaks of the RUs, plural, without saying which.
	exceptionRe = regexp.MustCompile(`\b(?:(?:exceto|salvo|excecao)\b(?:\W+\w+){0,3}?|menos(?: (?:[ao]s?|d[aeo]s?|n[ao]s?|em|rus?|campus|campi|unidades?|restaurantes?))*)\W+` + otherCampus)
	everyRURe   = regexp.MustCompile(`\b(?:rus|campi|restaurantes universitarios)\b|^(?:unidades|restaurantes)\b`)
	otherRUsRe  = regexp.MustCompile(`\b(?:rus|campi|unidades|restaurantes)(?: universitarios)?(?:[ (:–-]+(?:d[aeo]s?|n[ao]s?|em|campus|campi|(?:interior|sul|norte),?))*[ (:–-]+` + otherCampus)
	allRUsRe    = regexp.MustCompile(`\btod[ao]s [ao]s (?:\d+ )?(?:rus|campi|unidades|restaurantes)\b`)
	// farRUsRe is otherRUsRe with words between: "RUs fecham em Alegre".
	farRUsRe = regexp.MustCompile(`\b(?:rus|campi|unidades|restaurantes)(?:[ (:]+[\w/-]*\w){0,5}?[ (:]+` + otherCampus)
	// menuTitleRe matches the title of a menu, with nothing else to say:
	// "Almoço (Goiabeiras e Maruipe) - 21/12/26". A mistyped meal ("Amoço")
	// counts if the campus and the date are there.
	menuTitleRe  = regexp.MustCompile(`^(?:(?:desjejum|almoco|jantar)(?:` + titleCampus + `)?\s*[-–:]?\s*[\d/.-]*|(?:al?m|al\S*co|jan?t|ja\S*tar|des?j)\S*` + titleCampus + `\s*[-–:]?\s*\d[\d/.]*)$`)
	menuCampusRe = regexp.MustCompile(`\b(?:goiabeiras|maruipe)\b`)
	// closureRe matches what makes a dated meal title an announcement.
	closureRe = regexp.MustCompile(`\b(?:suspens|cancelad|fech|recesso|nao|sem\b|horario|encerr|interromp|antecipad|adiad|atras|alterac|mudanc|comeca|as \d|a partir)`)
)

// isMenuPost tells the menus of the feed from its notices. A post titled like a
// meal is a menu by its sections: two, since a news post may have a bold
// "Bebida". With a text instead, it is the note of a meal if the title says
// just which one. With neither, it is a menu not filled in yet if the title
// has the campus and the date and announces nothing.
func isMenuPost(title string, isMeal, dated bool, items []Item, notice string) bool {
	key := foldKey(title)
	plain := menuTitleRe.MatchString(key)
	menuLike := isMeal || plain || strings.HasPrefix(key, "cardapio")
	switch {
	case sections(items) > 1:
		return menuLike
	case notice != "":
		return plain && isMeal && dated
	default:
		return plain || menuLike && dated && menuCampusRe.MatchString(key) && !closureRe.MatchString(key)
	}
}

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
	if !otherCampusRe.MatchString(key) || strings.Contains(key, "goiabeiras") {
		return true
	}
	// "RU de Alegre fecha, exceto São Mateus" is not about every RU.
	if loc := exceptionRe.FindStringIndex(key); loc != nil && !otherCampusRe.MatchString(key[:loc[0]]) {
		return true
	}
	key = otherRUsRe.ReplaceAllString(key, "")
	return allRUsRe.MatchString(key) || everyRURe.MatchString(farRUsRe.ReplaceAllString(key, ""))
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
