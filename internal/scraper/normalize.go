// Package scraper reads the RU menu from https://ru.ufes.br (docs/SPEC.md §3).
package scraper

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Dish is one dish line after normalization (docs/SPEC.md §3.5).
type Dish struct {
	Name string   // display name, without tags or markers
	Key  string   // normalized key: lowercase, no accents, collapsed spaces
	Tags []string // e.g. "não contém glúten", "vegano"
	// Unknown lists asterisk markers with no known meaning (e.g. "**"),
	// dropped from the name; callers log them.
	Unknown []string
	// NotVegan is set when the line called the dish vegan and also said that
	// it contains something of animal origin: the tag was dropped, and callers
	// log it.
	NotVegan bool
}

var (
	parenRe   = regexp.MustCompile(`\(([^()]*)\)`)
	asterisks = regexp.MustCompile(`\*+`)
	spacedBar = regexp.MustCompile(`\s+/\s+`)
)

// canonicalTags maps the NormKey of known tags to their display spelling, so
// "(nao contem gluten)" and "(não contém glúten)" become the same tag.
var canonicalTags = map[string]string{
	"contem gluten":      "contém glúten",
	"nao contem gluten":  "não contém glúten",
	"contem lactose":     "contém lactose",
	"nao contem lactose": "não contém lactose",
	"contem ovo":         "contém ovo",
	"nao contem ovo":     "não contém ovo",
	"sem gluten":         "sem glúten",
	"sem lactose":        "sem lactose",
	"vegano":             "vegano",
	"vegana":             "vegano",
	"vegetariano":        "vegetariano",
	"vegetariana":        "vegetariano",

	"tem opcao vegana":      tagVeganOption,
	"tem opcao vegetariana": tagVegetarianOption,
}

// The option tags say that a vegan or vegetarian version is served too: the
// dish itself is neither.
const (
	tagVegan            = "vegano"
	tagVegetarian       = "vegetariano"
	tagVeganOption      = "tem opção vegana"
	tagVegetarianOption = "tem opção vegetariana"
)

// defaultMarks is what asterisks mean in a dish typed by a person (the admin
// or a report), by how many there are. In a menu of the site, the legend of
// each meal decides (see legendTag).
var defaultMarks = map[int]string{3: tagVegan, 4: tagVegetarian}

// tagWords mark a parenthesized text as dietary information. Anything else in
// parentheses, such as "Suco (Caju)" or "Café (sem açúcar)", is part of the
// dish name.
var tagWords = []string{"contem", "gluten", "lactose", "vegan", "vegetarian"}

// ParseDish splits a raw dish line into name, key and tags.
// Tags come from parentheses with dietary information (split on "/") and
// from asterisk markers anywhere in the line: "***" means vegan and "****"
// vegetarian. Other markers are dropped and reported in Unknown.
// ok is false when nothing is left of the name (e.g. a line that is only
// "(vegano)" or "***"); callers must discard such lines.
func ParseDish(raw string) (d Dish, ok bool) { return parseDish(raw, defaultMarks) }

// parseDish is ParseDish with the tag of each marker, by its length.
func parseDish(raw string, marks map[int]string) (d Dish, ok bool) {
	s, tags := extractTags(cleanSpace(raw))

	var unknown []string
	for _, m := range asterisks.FindAllString(s, -1) {
		if tag, ok := marks[len(m)]; ok {
			tags = append(tags, tag)
		} else {
			unknown = append(unknown, m)
		}
	}
	s = cleanSpace(asterisks.ReplaceAllString(s, " "))

	d = Dish{Name: s, Key: NormKey(s), Tags: dedupTags(tags), Unknown: unknown}
	d.Tags, d.NotVegan = dropFalseVegan(d.Tags)
	return d, d.Key != ""
}

var (
	// clauseRe finds where each statement of a folded tag starts: "contém
	// glúten e não contém lactose" has two.
	clauseRe = regexp.MustCompile(`\b(?:nao contem|podem? conter|podendo conter|contem|com|sem)\b`)
	animalRe = regexp.MustCompile(`\b(?:lactose|leite|ovos?|queijos?|manteiga|mel)\b`)
	// notAnimalRe matches what only sounds like it, and traces.
	notAnimalRe = regexp.MustCompile(`\btracos de .*|\b(?:leite|queijo|manteiga) (?:vegetal|vegan[ao]|de (?:coco|soja|aveia|arroz|amendoas?|amendoim|castanhas?|cacau))\b`)
)

// hasAnimal reports whether a tag says that the dish has something of animal
// origin.
func hasAnimal(tag string) bool {
	key := foldKey(tag)
	starts := clauseRe.FindAllStringIndex(key, -1)
	for i, at := range starts {
		end := len(key)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		word := key[at[0]:at[1]]
		if (word == "contem" || word == "com") && animalRe.MatchString(notAnimalRe.ReplaceAllString(key[at[1]:end], "")) {
			return true
		}
	}
	return false
}

// dropFalseVegan removes "vegano" from a dish that also "contém lactose" or
// "contém ovo". The RU site publishes both at times, and there is no telling
// which one is wrong: a wrong "vegano" is worse than a missing one.
func dropFalseVegan(tags []string) (kept []string, dropped bool) {
	if !slices.Contains(tags, tagVegan) || !slices.ContainsFunc(tags, hasAnimal) {
		return tags, false
	}
	return slices.DeleteFunc(tags, func(t string) bool { return t == tagVegan }), true
}

// extractTags removes the dietary tags in parentheses from s and returns the
// remaining text and the tags found, in order. Pieces of a parenthesis that
// are not tags stay in the name: "Suco (contém glúten / Caju)" keeps "(Caju)".
func extractTags(s string) (string, []string) {
	var tags []string
	s = parenRe.ReplaceAllStringFunc(s, func(p string) string {
		t, rest := splitTags(p[1 : len(p)-1])
		tags = append(tags, t...)
		if len(rest) == 0 {
			return " "
		}
		return "(" + strings.Join(rest, " / ") + ")"
	})
	return cleanSpace(s), tags
}

// splitTags splits the text inside a parenthesis into tags and the pieces
// that are not tags. "/" separates tags when every piece is a tag; otherwise
// only " / " (with spaces) does, so "alface c/ tomate" never splits.
func splitTags(inner string) (tags, rest []string) {
	if !isTag(inner) {
		return nil, []string{inner}
	}
	parts := strings.Split(inner, "/")
	for _, p := range parts {
		if strings.TrimSpace(p) != "" && !isTag(p) {
			parts = spacedBar.Split(inner, -1)
			break
		}
	}
	for _, p := range parts {
		p = cleanSpace(p)
		switch {
		case p == "":
		case isTag(p):
			tags = append(tags, strings.ToLower(p))
		default:
			rest = append(rest, p)
		}
	}
	return tags, rest
}

func isTag(s string) bool {
	k := foldKey(s)
	for _, w := range tagWords {
		if strings.Contains(k, w) {
			return true
		}
	}
	return false
}

// dedupTags maps known tags to their canonical spelling and drops tags whose
// NormKey was already seen, keeping the first occurrence.
func dedupTags(tags []string) []string {
	var out []string
	seen := make(map[string]bool, len(tags))
	for _, t := range tags {
		k := foldKey(t)
		if c, ok := canonicalTags[k]; ok {
			t, k = c, foldKey(c)
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, t)
	}
	return out
}

// NormKey is the identity of a dish or section title: lowercase, without
// accents, dietary tags or asterisks, and with whitespace collapsed.
// Parentheses that are part of the name, as in "Suco (Caju)", are kept.
func NormKey(s string) string {
	s, _ = extractTags(s)
	return foldKey(strings.ReplaceAll(s, "*", " "))
}

// foldKey lowercases s, removes accents and collapses whitespace.
func foldKey(s string) string {
	// The chain keeps internal buffers, so it cannot be shared between
	// goroutines; build one per call.
	strip := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(strip, strings.ToLower(s))
	if err != nil {
		out = strings.ToLower(s)
	}
	return cleanSpace(out)
}

// cleanSpace trims and collapses every Unicode space (the RU site uses NBSP).
func cleanSpace(s string) string {
	return strings.Join(strings.FieldsFunc(s, unicode.IsSpace), " ")
}
