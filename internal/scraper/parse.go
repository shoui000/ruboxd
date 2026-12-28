package scraper

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // meal dates are in America/Sao_Paulo on any host
	"unicode"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/text/unicode/norm"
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

// ComponentOf maps a section title ("Prato principal", "OPÇÃO", "Saladas")
// to its component; ok is false for an unknown title. Case, accents and the
// plural do not matter: the site writes both "Salada" and "Saladas".
func ComponentOf(title string) (component string, ok bool) {
	key := NormKey(title)
	if component, ok = components[key]; ok {
		return component, true
	}
	component, ok = components[singularKey(key)]
	return component, ok
}

// singularKey turns each word of a folded key into its Portuguese singular
// ("pratos principais" -> "prato principal", "guarnicoes" -> "guarnicao").
// The rules are crude, so the result is only looked up in components.
func singularKey(key string) string {
	words := strings.Fields(key)
	for i, w := range words {
		switch {
		case strings.HasSuffix(w, "oes"), strings.HasSuffix(w, "aes"):
			words[i] = w[:len(w)-3] + "ao"
		case strings.HasSuffix(w, "ais"):
			words[i] = w[:len(w)-3] + "al"
		case len(w) > 1 && strings.HasSuffix(w, "s"):
			words[i] = w[:len(w)-1]
		}
	}
	return strings.Join(words, " ")
}

// IsComponent tells whether c is a known component of the schema ("outro",
// for unknown sections, is not one).
func IsComponent(c string) bool {
	for _, v := range components {
		if v == c {
			return true
		}
	}
	return false
}

// Lines of a shared menu sometimes carry a campus prefix, as in
// "Goiabeiras: Melancia", "Maruípe - Pé de Moleque" or
// "Goiabeiras e Maruípe: Melancia". This app is for Goiabeiras.
var campusRe = regexp.MustCompile(`(?i)^(goiabeiras|maru[ií]pe)(?:\s+e\s+(goiabeiras|maru[ií]pe))?\s*[:\-–]\s*`)

// campusAfterRe matches a dish with its campus after it, at the start of a
// line that may go on with the dish of the other campus:
// "Caju (Goiabeiras) / Abacaxi (Maruipe)" or "Melancia ou Paçoca em
// Goiabeiras e Cocada em Maruípe". Groups: the dish, the campuses (in
// parentheses or after "em"), and the tags and markers that follow them.
var campusAfterRe = regexp.MustCompile(`(?i)^(.*?)(?:\(\s*(?:em\s+)?(goiabeiras|maru[ií]pe)(?:\s*(?:/|,|\be\b)\s*(goiabeiras|maru[ií]pe))?\s*\)|\bem\s+(goiabeiras|maru[ií]pe)(?:\s+e\s+(?:em\s+)?(goiabeiras|maru[ií]pe))?)((?:\s*(?:\*+|\([^()]*\)))*)[\s.]*(?:$|(?:[/;,–-]|\be\s)\s*)`)

var (
	campusNameRe = regexp.MustCompile(`(?i)goiabeiras|maru[ií]pe`)
	// notJustNameRe finds, before a campus, more than the name of a dish:
	// "não disponível em Maruípe", "só em Goiabeiras", "Melancia, em …".
	notJustNameRe = regexp.MustCompile(`(?i)(?:^|\s)(?:exceto|menos|salvo|fora|falta|n[ãa]o|indispon[ií]vel)(?:\s|$)|(?:\s(?:s[óo]|somente|apenas|servid[ao]s?|dispon[ií]vel)|[\s,;:|/–-])$`)
	// A dish is dropped as only for Maruípe when it is surely one dish: plain
	// words, with tags only at the end, and none of joinRe.
	oneDishRe = regexp.MustCompile(`^[\p{L}\s]+(?:\([^()]*\)\s*)*\**\s*$`)
	joinRe    = regexp.MustCompile(`(?i)\s(?:e|ou|mais|por|pel[ao]|lugar|vez)\s`)
)

// goiabeirasDishes returns the dishes of a menu line that are served in
// Goiabeiras, without the campus: usually the line itself. A line with a
// campus after the dish is split only when all of it is understood. Otherwise
// it stays whole: a strange name is better than a missing dish.
func goiabeirasDishes(line string) []string {
	line = norm.NFC.String(line)
	prefix := campusRe.FindStringSubmatch(line)
	if prefix != nil {
		if !isGoiabeiras(prefix[1]) && !isGoiabeiras(prefix[2]) {
			return nil
		}
		line = line[len(prefix[0]):]
	}
	var out []string
	for rest := line; rest != ""; {
		m := campusAfterRe.FindStringSubmatch(rest)
		if m == nil {
			return []string{line}
		}
		name := strings.TrimSpace(parenRe.ReplaceAllString(m[1], ""))
		here := slices.ContainsFunc(m[2:6], isGoiabeiras)
		switch {
		case name == "", campusNameRe.MatchString(m[1] + m[6]), notJustNameRe.MatchString(name),
			!here && (!oneDishRe.MatchString(m[1]) || joinRe.MatchString(name)): // "Caju ou Abacaxi (Maruípe)": is Caju served here?
			return []string{line}
		case here:
			out = append(out, m[1]+m[6])
		}
		rest = rest[len(m[0]):]
	}
	if len(out) == 0 && prefix != nil { // "Goiabeiras: Caju (Maruípe)"
		return []string{line}
	}
	return out
}

// footnoteRe matches lines that start like a legend: asterisks and a space.
// A line like that is a footnote only after the blank paragraph that
// separates the legend from the menu, or when its text is a known legend
// ("* Cardápio sujeito a alterações."); otherwise "* Lasanha" is a dish.
var (
	footnoteRe = regexp.MustCompile(`^\*+\s`)
	legendRe   = regexp.MustCompile(`(?i)^\*+\s*(o\s+)?(card[aá]pio|informamos|prepara[cç][aã]o|todas\s+as)`)
)

var (
	// legendEntryRe finds each marker and its text in a legend line.
	legendEntryRe = regexp.MustCompile(`(\*+)\s*([^*]+)`)
	// The next ones match text folded by foldKey.
	legendPlainRe = regexp.MustCompile(`^(?:(?:preparac(?:ao|oes)|pratos?) )?(?:vegan|vegetarian)[ao]s?(?: (?:e|ou) (?:vegan|vegetarian)[ao]s?)?$`)
	// An option, with nothing but known words around it: "molho vegano",
	// "será retirada a opção" and "opção vegana esgotada" do not match.
	legendOptionRe = regexp.MustCompile(`^(?:(?:sera|serao|havera|tera|com|preparac(?:ao|oes)|pratos?|servid[ao]s?|ofertad[ao]s?|[ao]|uma?|\d+) )*` +
		`(?:(?:opc(?:ao|oes)|cubas?|vers(?:ao|oes))(?: de (?:opcao|preparacao))?|ofertad[ao]s?(?: uma?| \d+)? (?:preparacao|prato)) ` +
		`(?:vegan|vegetarian)[ao]s?(?: d[ao] (?:preparacao|prato)(?: principal)?)?(?: disponivel)?$`)
	// legendRemarkRe matches the remarks that do not contradict a diet, and
	// legendDairyRe those that contradict only "vegan". Any other "contém"
	// gives no tag.
	legendRemarkRe = regexp.MustCompile(`[ (,.]+(?:(?:sem|nao contem|podem? conter|podendo conter) ` + allergen + `(?:(?:, | e | ou )` + allergen + `)*|contem gluten)\b\)?`)
	legendDairyRe  = regexp.MustCompile(`[ (,.]+contem (?:leite|lactose|ovos?|queijo)(?: e (?:leite|lactose|ovos?|queijo))*\b\)?`)
	// legendNotRe matches a legend that denies the diet or the option.
	legendNotRe = regexp.MustCompile(`\b(?:nao|contem)\b`)
	// legendNoOptionRe is checked before the remarks go.
	legendNoOptionRe = regexp.MustCompile(`\bsem (?:opc|cuba|vers|prepar)`)
	// legendDietRe matches a legend with the diet alone: "***Vegano".
	legendDietRe = regexp.MustCompile(`(?i)^\*+\s*(?:vegan|vegetarian)[ao]s?[.;]?$`)
	// legendOfferRe matches an option note, also without the space.
	legendOfferRe = regexp.MustCompile(`(?i)^\*+\s*(?:ser[aá]|ser[aã]o|haver[aá]|prepara[cç][oõ]es)\s`)
)

// allergen matches what a remark of the legend may name, in folded text.
const allergen = `(?:tracos de )?(?:gluten|lactose|leite|ovos?|queijos?|soja|amendoim|castanhas?|ingredientes de origem animal)`

// legendMark is what a marker of n asterisks means in a meal.
type legendMark struct {
	n   int
	tag string
}

// legendMarks reads a line of the legend that says what markers mean in this
// meal: "*** Preparação vegana." gives 3 and "vegano". The site also uses
// markers for a dish with a separate vegan or vegetarian version ("**** Será
// ofertada opção vegetariana da preparação."): that dish may have meat, so
// it gets the tag "tem opção vegetariana" instead. Any other wording is left
// out, and so is any other line, such as a dish ("***Torta Vegana").
func legendMarks(line string) []legendMark {
	// Without a space after the marker it may be a dish ("***Opção Vegana").
	if !footnoteRe.MatchString(line) && !isLegendText(line) {
		return nil
	}
	var out []legendMark
	for _, m := range legendEntryRe.FindAllStringSubmatch(line, -1) {
		if tag := legendTag(m[2]); tag != "" {
			out = append(out, legendMark{len(m[1]), tag})
		}
	}
	return out
}

// isLegendText reports whether a line reads as a legend and not as a dish,
// also without a space after the marker.
func isLegendText(line string) bool {
	return legendRe.MatchString(line) || legendOfferRe.MatchString(line) || legendDietRe.MatchString(line)
}

// legendTag returns the tag a legend text stands for, or "".
func legendTag(text string) string {
	key := foldKey(text)
	if legendNoOptionRe.MatchString(key) {
		return ""
	}
	key = legendRemarkRe.ReplaceAllString(key, "")
	if !strings.Contains(key, "vegan") {
		key = legendDairyRe.ReplaceAllString(key, "")
	}
	if legendNotRe.MatchString(key) {
		return ""
	}
	if tag := dietTag(key); tag != "" {
		return tag
	}
	// "Preparação vegana. Cardápio sujeito a alterações."
	first, rest, _ := strings.Cut(key, ". ")
	if strings.Trim(rest, " .") != "cardapio sujeito a alteracoes" {
		return ""
	}
	return dietTag(first)
}

// dietTag is legendTag for a folded text without remarks.
func dietTag(key string) string {
	key = strings.TrimSuffix(strings.Trim(key, " .;,:=/|-–"), " e")
	// "Vegana ou vegetariana" only guarantees vegetarian.
	vegetarian, vegan := strings.Contains(key, "vegetarian"), strings.Contains(key, "vegan")
	switch {
	case legendNotRe.MatchString(key) || !vegetarian && !vegan:
		return ""
	case legendPlainRe.MatchString(key):
		if vegetarian {
			return tagVegetarian
		}
		return tagVegan
	case vegetarian && vegan: // which one is the option?
		return ""
	case legendOptionRe.MatchString(key):
		if vegetarian {
			return tagVegetarianOption
		}
		return tagVeganOption
	}
	return ""
}

// namesDiet reports whether a folded text names a diet.
func namesDiet(key string) bool {
	return strings.Contains(key, "vegan") || strings.Contains(key, "vegetarian")
}

// readMarks collects the markers explained in the lines of a meal. One
// explained in two different ways is left out.
func readMarks(lines []bodyLine) map[int]string {
	marks, conflict := map[int]string{}, map[int]bool{}
	for _, l := range lines {
		// These lines are known to be the legend, with a space or not.
		for _, m := range legendEntryRe.FindAllStringSubmatch(l.text, -1) {
			n, tag := len(m[1]), legendTag(m[2])
			if tag == "" {
				// "*** Não é preparação vegana." after "*** Preparação vegana."
				conflict[n] = conflict[n] || namesDiet(foldKey(m[2]))
				continue
			}
			if old, ok := marks[n]; ok && old != tag {
				conflict[n] = true
			}
			marks[n] = tag
		}
	}
	for n := range conflict {
		delete(marks, n)
	}
	return marks
}

// splitLegend separates the lines of a menu from its legend: the footnotes
// that close it, and the notes about a marker written right under a dish.
// What comes after the footnotes, from the next section title on, is dropped:
// it is not this menu.
func splitLegend(lines []bodyLine) (menu, legend []bodyLine) {
	seen := map[string]bool{}
	seenSection, sawBlank := false, false
	for i, l := range lines {
		marks := legendMarks(l.text)
		switch {
		case l.blank:
			sawBlank = seenSection
			menu = append(menu, l)
			continue
		case l.bold && len(marks) == 0:
			seenSection = true
			if c, ok := sectionComponent(l.text); ok {
				seen[c] = true
			}
			menu = append(menu, l)
			continue
		case !seenSection && len(marks) > 0:
			legend = append(legend, l)
			continue
		case !seenSection:
			menu = append(menu, l)
			continue
		}
		known := legendRe.MatchString(l.text)
		if len(marks) > 0 {
			_, goesOn := menuGoesOn(lines[i+1:], seen)
			if isLegendText(l.text) {
				// An option note right under its dish never closes the menu.
				if goesOn && atSection(lines[i+1:]) || !known && !lines[i-1].blank {
					legend = append(legend, l)
					continue
				}
			} else if goesOn || !lines[i-1].blank {
				menu = append(menu, l) // a dish: "*** Prato Vegetariano"
				continue
			}
		} else if !footnoteRe.MatchString(l.text) || !sawBlank && !known {
			menu = append(menu, l)
			continue
		}
		end := i
		for end < len(lines) && !hasSection(lines[end:end+1]) {
			end++
		}
		return menu, append(legend, lines[i:end]...)
	}
	return menu, legend
}

// menuGoesOn reports whether there are more known sections in lines, and
// whether they belong to the same menu: one seen before starts another.
func menuGoesOn(lines []bodyLine, seen map[string]bool) (more, same bool) {
	same = true
	for _, l := range lines {
		if c, ok := sectionComponent(l.text); l.bold && ok {
			more = true
			same = same && !seen[c]
		}
	}
	return more, more && same
}

// atSection reports whether the next line, legend apart, is a known section.
func atSection(lines []bodyLine) bool {
	for _, l := range lines {
		if !l.blank && len(legendMarks(l.text)) == 0 {
			return hasSection([]bodyLine{l})
		}
	}
	return false
}

// hasSection reports whether a known section starts in lines.
func hasSection(lines []bodyLine) bool {
	more, _ := menuGoesOn(lines, nil)
	return more
}

// lineBreak stands for <br> while a paragraph is split into lines.
const lineBreak = "\uE000"

// bodyLine is one line of a meal body: a paragraph, or part of one split at <br>.
type bodyLine struct {
	text  string
	bold  bool // the whole paragraph is bold: a section title or a bold notice
	blank bool
}

func bodyLines(sel *goquery.Selection) []bodyLine {
	var out []bodyLine
	sel.Find("p").Each(func(_ int, p *goquery.Selection) {
		p.Find("br").ReplaceWithHtml(lineBreak)
		raw := p.Text()
		whole := cleanSpace(strings.ReplaceAll(raw, lineBreak, " "))
		switch {
		case whole == "":
			out = append(out, bodyLine{blank: true})
		case isBold(p, whole):
			out = append(out, bodyLine{text: whole, bold: true})
		default:
			for _, part := range strings.Split(raw, lineBreak) {
				if t := cleanSpace(part); t != "" {
					out = append(out, bodyLine{text: t})
				}
			}
		}
	})
	return out
}

// sectionOrder is the usual order of the sections of breakfast and of lunch
// and dinner.
var sectionOrder = [][]string{
	{"pao", "complemento", "bebida", "suco", "fruta"},
	{"salada", "prato_principal", "opcao", "acompanhamento", "guarnicao", "sobremesa", "suco"},
}

// boldTitles marks as titles the section titles that the site forgot to put
// in bold (<p>Complemento</p>). The names of some sections are also dishes
// ("Fruta" as a dessert), so the line must be between two dishes and be just
// the name of a section that the meal does not have, in its usual place among
// the ones it has. "Suco" is never marked: it is a common dish of "Bebida".
//
// The lines come from splitLegend: just this menu, without its footnotes.
func boldTitles(lines []bodyLine) {
	component := func(l bodyLine) string {
		if !l.bold && strings.ContainsAny(l.text, "*(") {
			return "" // a dish: "Fruta (não contém lactose)"
		}
		c, _ := sectionComponent(l.text)
		return c
	}
	var seen []string
	for _, l := range lines {
		if c := component(l); l.bold && c != "" {
			seen = append(seen, c)
		}
	}
	var order []string // of this meal; none when its sections do not tell
	for _, o := range sectionOrder {
		if slices.ContainsFunc(seen, func(c string) bool { return c != "suco" }) &&
			!slices.ContainsFunc(seen, func(c string) bool { return !slices.Contains(o, c) }) {
			order = o
		}
	}
	// skip tells the lines that ParseBody drops: blank or only for the other
	// campus.
	skip := func(l bodyLine) bool {
		m := campusRe.FindStringSubmatch(l.text)
		return l.blank || m != nil && !isGoiabeiras(m[1]) && !isGoiabeiras(m[2])
	}

	current := -1      // place in order of the section being read
	afterDish := false // whether the last line was a dish
	for i, l := range lines {
		if skip(l) {
			continue
		}
		c := component(l)
		place := slices.Index(order, c)
		if l.bold {
			current, afterDish = place, false
			continue
		}
		rest := lines[i+1:]
		dish := slices.IndexFunc(rest, func(n bodyLine) bool { return !skip(n) })
		title := slices.IndexFunc(rest, func(n bodyLine) bool { return n.bold && component(n) != "" })
		if afterDish && c != "suco" && current >= 0 && place > current && !slices.Contains(seen, c) &&
			dish >= 0 && !rest[dish].bold && slices.Index(order, component(rest[dish])) < 0 &&
			(title < 0 || slices.Index(order, component(rest[title])) > place) {
			lines[i].bold = true
			seen = append(seen, c)
			current, afterDish = place, false
			continue
		}
		afterDish = true
	}
}

// sectionComponent maps a section title ("Salada:", "Prato Principal") to
// its component.
func sectionComponent(title string) (string, bool) {
	return ComponentOf(strings.TrimRight(title, ": "))
}

// ParseBody reads the body of one meal: <p><strong>Section</strong></p>
// followed by one <p> per dish (or several dishes split by <br>).
//
// A body with no known section title is a notice, which is how the site
// announces a cancelled meal, also when the notice is in bold. In a menu,
// footnotes close it and text after them is ignored, and text before the
// first section ("Cardápio especial de Natal") is not a notice.
//
// The footnotes also say what the asterisks of the dishes mean, which changes
// from meal to meal. A marker they do not explain gives no tag (it goes to
// Dish.Unknown): a wrong "vegano" is worse than a missing one.
func ParseBody(sel *goquery.Selection) (items []Item, notice string, unknown []string) {
	lines := bodyLines(sel)
	if !hasSection(lines) {
		var notes []string
		for _, l := range lines {
			if !l.blank && !legendRe.MatchString(l.text) {
				notes = append(notes, strings.TrimSpace(strings.TrimLeft(l.text, "* ")))
			}
		}
		return nil, strings.Join(notes, "\n"), nil
	}

	lines, legend := splitLegend(lines)
	boldTitles(lines)
	marks := readMarks(legend)
	var component, title string
	seenSection := false
	for _, l := range lines {
		switch {
		case l.blank:
			continue
		case l.bold:
			title, seenSection = strings.TrimRight(l.text, ": "), true
			var ok bool
			if component, ok = sectionComponent(title); !ok {
				component = "outro"
				unknown = append(unknown, title)
			}
			continue
		case !seenSection:
			continue
		}
		for _, text := range goiabeirasDishes(l.text) {
			dish, ok := parseDish(text, marks)
			if !ok {
				continue
			}
			it := Item{Component: component, Dish: dish}
			if component == "outro" {
				it.SectionTitle = title
			}
			items = append(items, it)
		}
	}
	return items, "", unknown
}

// isBold reports whether the paragraph is only bold text, also when the text
// is split in several tags ("<strong>Prato</strong> <strong>Principal</strong>").
func isBold(p *goquery.Selection, text string) bool {
	bold := p.Find("strong, b").Map(func(_ int, s *goquery.Selection) string { return s.Text() })
	joined := strings.Join(bold, "")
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
// error joins the rows that look like a meal but could not be read; the
// menus returned with it are valid and should still be saved.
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

// saoPaulo is where meal dates are counted.
var saoPaulo = mustLoadLocation("America/Sao_Paulo")

func mustLoadLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(fmt.Sprintf("load %s: %v", name, err)) // tzdata is embedded, so this cannot fail
	}
	return loc
}

// contentDate returns the meal date in the content attribute
// ("2026-11-30T00:00:00-03:00"), counted in America/Sao_Paulo, or "" when it
// is missing or malformed.
func contentDate(sel *goquery.Selection) string {
	c, ok := sel.Find("[content]").Attr("content")
	if !ok {
		return ""
	}
	if t, err := time.Parse(time.RFC3339, c); err == nil {
		return t.In(saoPaulo).Format(time.DateOnly)
	}
	if _, err := time.Parse(time.DateOnly, c); err == nil {
		return c
	}
	return ""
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
