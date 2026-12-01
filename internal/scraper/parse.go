package scraper

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/PuerkitoBio/goquery"
)

// Kind is a meal of the day.
type Kind string

const (
	Desjejum Kind = "desjejum"
	Almoco   Kind = "almoco"
	Jantar   Kind = "jantar"
)

// Item is one dish served in a meal, in page order.
type Item struct {
	Component    string // see components; "outro" for unknown sections
	SectionTitle string // original title, kept for "outro"
	Dish         Dish
}

// Menu is everything published for one meal.
type Menu struct {
	Date    string // YYYY-MM-DD, America/Sao_Paulo
	Kind    Kind
	Items   []Item
	Notice  string   // free text published instead of a menu (e.g. meal cancelled)
	Unknown []string // section titles that mapped to "outro", to be logged
}

// components maps normalized section titles to schema components (SPEC §3.2).
var components = map[string]string{
	"pao":             "pao",
	"complemento":     "complemento",
	"bebida":          "bebida",
	"suco":            "suco",
	"fruta":           "fruta",
	"salada":          "salada",
	"prato principal": "prato_principal",
	"opcao":           "opcao",
	"acompanhamento":  "acompanhamento",
	"guarnicao":       "guarnicao",
	"sobremesa":       "sobremesa",
}

// Lines of a shared menu sometimes carry a campus prefix, as in
// "Goiabeiras: Melancia", "Maruípe - Pé de Moleque" or
// "Goiabeiras e Maruípe: Melancia". This app is for Goiabeiras.
var campusRe = regexp.MustCompile(`(?i)^(goiabeiras|maru[ií]pe)(?:\s+e\s+(goiabeiras|maru[ií]pe))?\s*[:\-–]\s*`)

// footnoteRe matches the legend lines under a menu: asterisks, a space and
// the text ("*** Preparação vegana."). "*Lasanha" (no space) is a dish.
var footnoteRe = regexp.MustCompile(`^\*+\s`)

// ParseBody reads the body of one meal: <p><strong>Section</strong></p>
// followed by one <p> per dish. Footnotes close the menu, and text after them
// is ignored. Text before the first section is a notice, which is how the site
// announces a cancelled meal, but only when no section follows it.
func ParseBody(sel *goquery.Selection) (items []Item, notice string, unknown []string) {
	var component, title string
	var notes []string
	seenSection, inFootnotes := false, false
	sel.Find("p").Each(func(_ int, p *goquery.Selection) {
		text := cleanSpace(p.Text())
		if text == "" {
			return
		}
		if isSectionTitle(p, text) {
			title, seenSection, inFootnotes = text, true, false
			var ok bool
			if component, ok = components[NormKey(strings.TrimRight(title, ": "))]; !ok {
				component = "outro"
				unknown = append(unknown, title)
			}
			return
		}
		if inFootnotes {
			return
		}
		if !seenSection {
			notes = append(notes, strings.TrimSpace(strings.TrimLeft(text, "* ")))
			return
		}
		if footnoteRe.MatchString(text) {
			inFootnotes = true
			return
		}
		if m := campusRe.FindStringSubmatch(text); m != nil {
			if !isGoiabeiras(m[1]) && !isGoiabeiras(m[2]) {
				return
			}
			text = text[len(m[0]):]
		}
		// A leading "*" points to a footnote; it is not part of the name.
		dish, ok := ParseDish(strings.TrimLeft(text, "*"))
		if !ok {
			return
		}
		it := Item{Component: component, Dish: dish}
		if component == "outro" {
			it.SectionTitle = title
		}
		items = append(items, it)
	})
	if seenSection {
		notes = nil // greetings or headings around a full menu are not a notice
	}
	return items, strings.Join(notes, "\n"), unknown
}

// isSectionTitle reports whether the paragraph is only bold text, also when
// the title is split in several <strong> ("<strong>Prato</strong> <strong>Principal</strong>").
func isSectionTitle(p *goquery.Selection, text string) bool {
	strong := p.Find("strong").Map(func(_ int, s *goquery.Selection) string { return s.Text() })
	joined := strings.Join(strong, "")
	return removeSpace(joined) != "" && removeSpace(joined) == removeSpace(text)
}

func removeSpace(s string) string { return strings.Join(strings.FieldsFunc(s, unicode.IsSpace), "") }

func isGoiabeiras(campus string) bool { return strings.EqualFold(campus, "goiabeiras") }

var (
	kindRe    = regexp.MustCompile(`^(desjejum|almoco|jantar)\b`)
	titleDate = regexp.MustCompile(`(?:^|[^\d])(\d{1,2})/(\d{1,2})/(\d{4}|\d{2})(?:[^\d]|$)`)
	// ErrNotMeal is returned for posts that are not a meal menu, such as
	// announcements published alongside the menus.
	ErrNotMeal = errors.New("not a meal")
	// ErrOtherCampus is returned for menus that are only for Maruípe.
	ErrOtherCampus = errors.New("other campus")
	// ErrNoDate is returned when a meal title has no valid date.
	ErrNoDate = errors.New("no date")
)

// parseKind reads the meal from the first word of a title.
func parseKind(title string) (Kind, error) {
	key := NormKey(title)
	m := kindRe.FindStringSubmatch(key)
	if m == nil {
		return "", fmt.Errorf("parse title %q: %w", title, ErrNotMeal)
	}
	if strings.Contains(key, "maruipe") && !strings.Contains(key, "goiabeiras") {
		return "", fmt.Errorf("parse title %q: %w", title, ErrOtherCampus)
	}
	return Kind(m[1]), nil
}

// ParseTitle reads titles such as "Almoço (Goiabeiras e Maruipe) - 30/11/26".
// The date may have a 2- or 4-digit year and 1- or 2-digit day and month.
func ParseTitle(title string) (Kind, string, error) {
	kind, err := parseKind(title)
	if err != nil {
		return "", "", err
	}
	m := titleDate.FindStringSubmatch(title)
	if m == nil {
		return "", "", fmt.Errorf("parse title %q: %w", title, ErrNoDate)
	}
	year := m[3]
	if len(year) == 2 {
		year = "20" + year
	}
	d, err := time.Parse("2/1/2006", m[1]+"/"+m[2]+"/"+year)
	if err != nil {
		return "", "", fmt.Errorf("parse title %q: %w: %w", title, ErrNoDate, err)
	}
	return kind, d.Format(time.DateOnly), nil
}

// ParseDayPage reads every meal on https://ru.ufes.br/cardapio/YYYY-MM-DD.
// Posts that are not a meal menu (announcements, Maruípe-only menus) are not
// an error: their titles come back in skipped, for the caller to log. The
// error joins the rows that look like a meal but could not be read.
func ParseDayPage(doc *goquery.Document) (menus []Menu, skipped []string, err error) {
	var errs []error
	doc.Find("#block-system-main .view-content > div").Each(func(_ int, row *goquery.Selection) {
		titleSel := row.Find(".views-field-title .field-content").First()
		title := cleanSpace(titleSel.Text())
		kind, err := parseKind(title)
		if err != nil {
			skipped = append(skipped, title)
			return
		}
		// The machine-readable date wins over the title text.
		date := contentDate(titleSel)
		if date == "" {
			if _, date, err = ParseTitle(title); err != nil {
				errs = append(errs, err)
				return
			}
		}
		items, notice, unknown := ParseBody(row.Find(".views-field-body .field-content"))
		menus = append(menus, Menu{Date: date, Kind: kind, Items: items, Notice: notice, Unknown: unknown})
	})
	if err := errors.Join(errs...); err != nil {
		return menus, skipped, fmt.Errorf("parse day page: %w", err)
	}
	return menus, skipped, nil
}

// contentDate returns the date in the content attribute
// ("2026-11-30T00:00:00-03:00"), or "" when it is missing or malformed.
func contentDate(sel *goquery.Selection) string {
	c, ok := sel.Find("[content]").Attr("content")
	if !ok || len(c) < 10 {
		return ""
	}
	if _, err := time.Parse(time.DateOnly, c[:10]); err != nil {
		return ""
	}
	return c[:10]
}

// Hash identifies a menu's content (SPEC §3.4): same dishes, components,
// order and tags give the same hash. Display-only differences (case,
// accents, spacing) do not change it.
func Hash(items []Item) [32]byte {
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "%s\x1f%s\x1f%s\x1f%s\x1e", it.Component, NormKey(it.SectionTitle), it.Dish.Key, strings.Join(tagKeys(it.Dish.Tags), "\x1d"))
	}
	return sha256.Sum256([]byte(b.String()))
}

// tagKeys folds tags so that spelling-only changes do not change the hash.
func tagKeys(tags []string) []string {
	out := make([]string, len(tags))
	for i, t := range tags {
		out[i] = NormKey(t)
	}
	return out
}
