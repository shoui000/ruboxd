package web

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"
)

//go:embed templates
var templateFS embed.FS

// Page is the data every page template receives. Data holds what is
// specific to the page.
type Page struct {
	Title string // shown before " · ruboxd"; empty shows just "ruboxd"
	Nav   string // active navigation item: hoje, pratos, estatisticas, convites, perfil
	Plain bool   // no navigation (login, sign-up, errors)
	User  *User  // signed-in user; nil hides the avatar
	// CSRF is the session's token. The layout sends it in the X-CSRF-Token
	// header of every HTMX request; forms also carry it in csrf_token.
	CSRF string
	Data any
}

// User is what the layout shows of the signed-in user.
type User struct {
	Username string
}

// renderer holds one template set per page, each made of the base layout
// plus the page's "main" block.
type renderer struct {
	base   *template.Template
	pages  map[string]*template.Template
	assets *assets
}

func newRenderer(a *assets, sourceURL string) (*renderer, error) {
	r := &renderer{pages: map[string]*template.Template{}, assets: a}
	funcs := template.FuncMap{
		"static":        a.url,
		"sourceURL":     func() string { return sourceURL },
		"initials":      initials,
		"stars":         formatStars,
		"avgStars":      formatAvgStars,
		"starsLabel":    starsLabel,
		"companionLine": companionLine,
		"reviewList":    reviewList,
		"dayReviewList": dayReviewList,
		"lower":         strings.ToLower,
		"hhmm":          hhmm,
		"htmxSrc":       func() string { return htmxSrc },
		"htmxSRI":       func() string { return htmxIntegrity },
	}
	var err error
	r.base, err = template.New("layout.html").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/partials/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse layout: %w", err)
	}
	files, err := fs.Glob(templateFS, "templates/pages/*.html")
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		b, err := templateFS.ReadFile(f)
		if err != nil {
			return nil, err
		}
		if err := r.addPage(strings.TrimSuffix(path.Base(f), ".html"), string(b)); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// addPage parses text, which must define "main", on a copy of the layout.
func (r *renderer) addPage(name, text string) error {
	t, err := r.base.Clone()
	if err != nil {
		return err
	}
	if _, err := t.New(name).Parse(text); err != nil {
		return fmt.Errorf("parse page %s: %w", name, err)
	}
	if t.Lookup("main") == nil {
		return fmt.Errorf("page %s does not define \"main\"", name)
	}
	r.pages[name] = t
	return nil
}

// render writes page name with status. It renders into a buffer first, so a
// template error becomes a clean 500 instead of half a page.
func (r *renderer) render(w http.ResponseWriter, status int, name string, p Page) error {
	t, ok := r.pages[name]
	if !ok {
		return fmt.Errorf("unknown page %q", name)
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "base", p); err != nil {
		return fmt.Errorf("render %s: %w", name, err)
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store") // pages are per user and change often
	w.WriteHeader(status)
	_, err := buf.WriteTo(w)
	return err
}

// initials returns the first two characters of a username for the avatar.
func initials(username string) string {
	var out []rune
	for _, c := range username {
		if c == '.' || c == '_' {
			continue
		}
		out = append(out, c)
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 && utf8.RuneCountInString(username) > 0 {
		out = []rune(username)[:1]
	}
	return string(out)
}
