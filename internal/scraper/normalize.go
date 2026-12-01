// Package scraper reads the RU menu from https://ru.ufes.br (docs/SPEC.md §3).
package scraper

import (
	"regexp"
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
}

var (
	parenRe    = regexp.MustCompile(`\(([^()]*)\)`)
	trailingAs = regexp.MustCompile(`\*+\s*$`)
	spacedBar  = regexp.MustCompile(`\s+/\s+`)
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
	"vegetariano":        "vegetariano",
}

// tagWords mark a parenthesized text as dietary information. Anything else in
// parentheses, such as "Suco (Caju)", is part of the dish name.
var tagWords = []string{"contem", "gluten", "lactose", "vegan", "vegetarian"}

// ParseDish splits a raw dish line into name, key and tags.
// Tags come from parentheses with dietary information (split on "/") and
// from trailing asterisks: "***" means vegan and "****" vegetarian.
// ok is false when nothing is left of the name (e.g. a line that is only
// "(vegano)" or "***"); callers must discard such lines.
func ParseDish(raw string) (d Dish, ok bool) {
	s, tags := extractTags(cleanSpace(raw))

	if m := trailingAs.FindString(s); m != "" {
		switch strings.Count(m, "*") {
		case 3:
			tags = append(tags, "vegano")
		case 4:
			tags = append(tags, "vegetariano")
		}
		s = cleanSpace(strings.TrimSuffix(s, m))
	}

	d = Dish{Name: s, Key: NormKey(s), Tags: dedupTags(tags)}
	return d, d.Key != ""
}

// extractTags removes the parentheses that hold dietary tags from s and
// returns the remaining text and the tags found, in order.
func extractTags(s string) (string, []string) {
	var tags []string
	s = parenRe.ReplaceAllStringFunc(s, func(p string) string {
		t, ok := splitTags(p[1 : len(p)-1])
		if !ok {
			return p
		}
		tags = append(tags, t...)
		return " "
	})
	return cleanSpace(s), tags
}

// splitTags reports whether the text inside a parenthesis is a list of tags
// and returns them. "/" separates tags only when every piece is a tag;
// otherwise only " / " (with spaces) does, so "alface c/ tomate" never splits.
func splitTags(inner string) ([]string, bool) {
	if !isTag(inner) {
		return nil, false
	}
	parts := strings.Split(inner, "/")
	for _, p := range parts {
		if strings.TrimSpace(p) != "" && !isTag(p) {
			parts = spacedBar.Split(inner, -1)
			break
		}
	}
	var tags []string
	for _, p := range parts {
		if p = strings.ToLower(cleanSpace(p)); p != "" {
			tags = append(tags, p)
		}
	}
	return tags, true
}

func isTag(s string) bool {
	k := foldKey(s)
	for _, w := range tagWords {
		if strings.Contains(k, w) {
			return true
		}
	}
	return strings.HasPrefix(k, "sem ")
}

// dedupTags maps known tags to their canonical spelling and drops tags whose
// NormKey was already seen, keeping the first occurrence.
func dedupTags(tags []string) []string {
	var out []string
	seen := make(map[string]bool, len(tags))
	for _, t := range tags {
		k := foldKey(t)
		if seen[k] {
			continue
		}
		seen[k] = true
		if c, ok := canonicalTags[k]; ok {
			t = c
		}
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
