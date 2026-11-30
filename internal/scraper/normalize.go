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
)

// ParseDish splits a raw dish line into name, key and tags.
// Tags come from parentheses (split on "/") and trailing asterisks:
// "***" means vegan and "****" vegetarian.
func ParseDish(raw string) Dish {
	s := cleanSpace(raw)
	var tags []string

	if m := trailingAs.FindString(s); m != "" {
		switch strings.Count(m, "*") {
		case 3:
			tags = append(tags, "vegano")
		case 4:
			tags = append(tags, "vegetariano")
		}
		s = strings.TrimSpace(strings.TrimSuffix(s, m))
	}

	var parenTags []string
	for _, m := range parenRe.FindAllStringSubmatch(s, -1) {
		for _, t := range strings.Split(m[1], "/") {
			if t = strings.ToLower(cleanSpace(t)); t != "" {
				parenTags = append(parenTags, t)
			}
		}
	}
	s = cleanSpace(parenRe.ReplaceAllString(s, " "))

	return Dish{Name: s, Key: NormKey(s), Tags: append(parenTags, tags...)}
}

var stripMarks = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

// NormKey is the identity of a dish or section title: lowercase, without
// accents, tags or asterisks, and with whitespace collapsed.
func NormKey(s string) string {
	s = parenRe.ReplaceAllString(s, " ")
	s = strings.ReplaceAll(s, "*", " ")
	out, _, err := transform.String(stripMarks, strings.ToLower(s))
	if err != nil {
		out = strings.ToLower(s)
	}
	return cleanSpace(out)
}

// cleanSpace trims and collapses every Unicode space (the RU site uses NBSP).
func cleanSpace(s string) string {
	return strings.Join(strings.FieldsFunc(s, unicode.IsSpace), " ")
}
