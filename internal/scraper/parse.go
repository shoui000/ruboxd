package scraper

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
	"time"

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

// The shared menu sometimes splits a line per campus. This app is for Goiabeiras.
var campusRe = regexp.MustCompile(`(?i)^(goiabeiras|maruipe)\s*:\s*`)

// ParseBody reads the body of one meal: <p><strong>Section</strong></p>
// followed by one <p> per dish. Footnotes (lines starting with "*" after a
// section) are ignored; text before the first section is kept as a notice,
// which is how the site announces a cancelled meal.
func ParseBody(sel *goquery.Selection) (items []Item, notice string, unknown []string) {
	var component, title string
	var notes []string
	seenSection := false
	sel.Find("p").Each(func(_ int, p *goquery.Selection) {
		text := cleanSpace(p.Text())
		if text == "" {
			return
		}
		if strong := cleanSpace(p.Find("strong").Text()); strong != "" && strong == text {
			title, seenSection = strong, true
			var ok bool
			if component, ok = components[NormKey(strong)]; !ok {
				component = "outro"
				unknown = append(unknown, strong)
			}
			return
		}
		if strings.HasPrefix(text, "*") && seenSection {
			component = "" // footnotes close the last section
			return
		}
		if component == "" {
			notes = append(notes, strings.TrimSpace(strings.TrimLeft(text, "* ")))
			return
		}
		if m := campusRe.FindStringSubmatch(NormKey(text)); m != nil {
			if m[1] != "goiabeiras" {
				return
			}
			text = text[strings.Index(text, ":")+1:]
		}
		it := Item{Component: component, Dish: ParseDish(text)}
		if component == "outro" {
			it.SectionTitle = title
		}
		if it.Dish.Key != "" {
			items = append(items, it)
		}
	})
	return items, strings.Join(notes, "\n"), unknown
}

var (
	kindByWord = map[string]Kind{"desjejum": Desjejum, "almoco": Almoco, "jantar": Jantar}
	shortDate  = regexp.MustCompile(`\b(\d{2})/(\d{2})/(\d{2})\b`)
)

// ParseTitle reads titles such as "Almoço (Goiabeiras e Maruipe) - 30/11/26".
func ParseTitle(title string) (Kind, string, error) {
	words := strings.Fields(NormKey(title))
	if len(words) == 0 {
		return "", "", fmt.Errorf("parse title %q: empty", title)
	}
	kind, ok := kindByWord[words[0]]
	if !ok {
		return "", "", fmt.Errorf("parse title %q: not a meal", title)
	}
	m := shortDate.FindStringSubmatch(title)
	if m == nil {
		return "", "", fmt.Errorf("parse title %q: no date", title)
	}
	d, err := time.Parse("02/01/06", m[0])
	if err != nil {
		return "", "", fmt.Errorf("parse title %q: %w", title, err)
	}
	return kind, d.Format(time.DateOnly), nil
}

// ParseDayPage reads every meal on https://ru.ufes.br/cardapio/YYYY-MM-DD.
func ParseDayPage(doc *goquery.Document) ([]Menu, error) {
	var menus []Menu
	var errs []error
	doc.Find("#block-system-main .view-content > div").Each(func(_ int, row *goquery.Selection) {
		titleSel := row.Find(".views-field-title .field-content").First()
		kind, date, err := ParseTitle(titleSel.Text())
		if err != nil {
			errs = append(errs, err)
			return
		}
		if c, ok := titleSel.Find("[content]").Attr("content"); ok && len(c) >= 10 {
			date = c[:10] // machine-readable date wins over the title text
		}
		items, notice, unknown := ParseBody(row.Find(".views-field-body .field-content"))
		menus = append(menus, Menu{Date: date, Kind: kind, Items: items, Notice: notice, Unknown: unknown})
	})
	if len(errs) > 0 {
		return menus, fmt.Errorf("parse day page: %v", errs)
	}
	return menus, nil
}

// Hash identifies a menu's content (SPEC §3.4): same dishes, components,
// order and tags give the same hash. Display-only differences (case,
// accents, spacing) do not change it.
func Hash(items []Item) [32]byte {
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "%s\x1f%s\x1f%s\x1f%s\x1e", it.Component, NormKey(it.SectionTitle), it.Dish.Key, strings.Join(it.Dish.Tags, "\x1d"))
	}
	return sha256.Sum256([]byte(b.String()))
}
