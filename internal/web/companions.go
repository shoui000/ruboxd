package web

import (
	"fmt"
	"strings"

	"github.com/shoui000/ruboxd/internal/scraper"
)

// companionVerbs start the companion line of a review (SPEC §4).
var companionVerbs = map[scraper.Kind]string{
	scraper.Desjejum: "tomou café com",
	scraper.Almoco:   "almoçou com",
	scraper.Jantar:   "jantou com",
}

// companionLine writes "almoçou com @ana.l, @bia_m e mais 2 pessoas", or ""
// when the review has no companions.
func companionLine(kind scraper.Kind, names []string, extra int) string {
	parts := make([]string, 0, len(names)+1)
	for _, n := range names {
		parts = append(parts, "@"+n)
	}
	switch {
	case extra == 1 && len(parts) == 0:
		parts = append(parts, "1 pessoa sem conta")
	case extra == 1:
		parts = append(parts, "mais 1 pessoa")
	case extra > 1 && len(parts) == 0:
		parts = append(parts, fmt.Sprintf("%d pessoas sem conta", extra))
	case extra > 1:
		parts = append(parts, fmt.Sprintf("mais %d pessoas", extra))
	}
	if len(parts) == 0 {
		return ""
	}
	list := parts[0]
	if len(parts) > 1 {
		list = strings.Join(parts[:len(parts)-1], ", ") + " e " + parts[len(parts)-1]
	}
	return companionVerbs[kind] + " " + list
}
