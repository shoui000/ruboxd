package web

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The app's copy of the design tokens must match docs/design/tokens.css,
// the source of truth (AGENTS.md, Frontend).
func TestTokensMatchDesign(t *testing.T) {
	design, err := os.ReadFile("../../docs/design/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	app, err := staticFS.ReadFile("static/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(design, app) {
		t.Error("internal/web/static/tokens.css differs from docs/design/tokens.css; copy it again")
	}
}

// Colors come only from the tokens: no hex, rgb() or hsl() outside tokens.css.
func TestNoLooseColors(t *testing.T) {
	loose := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|\b(rgba?|hsla?)\(`)
	err := fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".css") || p == "static/tokens.css" {
			return err
		}
		b, err := staticFS.ReadFile(p)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			if m := loose.FindString(line); m != "" {
				t.Errorf("%s:%d: loose color %q; use a token from tokens.css", p, i+1, m)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStatic(t *testing.T) {
	tests := []struct {
		path       string
		wantStatus int
		wantCache  string
		wantType   string
	}{
		{"/static/tokens.css", http.StatusOK, "public, max-age=300", "text/css; charset=utf-8"},
		{"/static/tokens.css?v=abc", http.StatusOK, "public, max-age=31536000, immutable", "text/css; charset=utf-8"},
		{"/static/fonts/fraunces-latin-opsz-normal.woff2?v=abc", http.StatusOK, "public, max-age=31536000, immutable", "font/woff2"},
		{"/static/fonts/fraunces-latin-opsz-italic.woff2", http.StatusOK, "public, max-age=300", "font/woff2"},
		{"/static/fonts/work-sans-latin-wght-normal.woff2", http.StatusOK, "", "font/woff2"},
		{"/static/fonts/Fraunces-OFL.txt", http.StatusOK, "", "text/plain; charset=utf-8"},
		{"/static/fonts/WorkSans-OFL.txt", http.StatusOK, "", "text/plain; charset=utf-8"},
		{"/static/fonts/nao-existe.woff2", http.StatusNotFound, "", "text/plain; charset=utf-8"},
		{"/static/fonts/", http.StatusNotFound, "", ""},
		{"/static/", http.StatusNotFound, "", ""},
		{"/static/nao-existe.css", http.StatusNotFound, "", ""},
		{"/static/../render.go", http.StatusNotFound, "", ""},
	}
	srv := staticHandler()
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantCache != "" && rec.Header().Get("Cache-Control") != tt.wantCache {
				t.Errorf("Cache-Control = %q, want %q", rec.Header().Get("Cache-Control"), tt.wantCache)
			}
			if tt.wantType != "" && rec.Header().Get("Content-Type") != tt.wantType {
				t.Errorf("Content-Type = %q, want %q", rec.Header().Get("Content-Type"), tt.wantType)
			}
		})
	}
}

// Every url() in the CSS points to an embedded file and carries its current
// hash as ?v=, the same URL assets.url gives the layout's preload: a font
// replaced without updating app.css would stay cached for a year under the
// old URL. Every font in static/fonts is used, and its license ships with it.
func TestCSSURLsAreVersioned(t *testing.T) {
	a, err := newAssets()
	if err != nil {
		t.Fatal(err)
	}
	urlRe := regexp.MustCompile(`url\(\s*["']?([^"')]+)["']?\s*\)`)
	used := map[string]bool{}
	err = fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".css") {
			return err
		}
		b, err := staticFS.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range urlRe.FindAllStringSubmatch(string(b), -1) {
			ref := m[1]
			if strings.HasPrefix(ref, "data:") {
				continue
			}
			name, _, _ := strings.Cut(ref, "?")
			want, err := a.url(name)
			if err != nil {
				t.Errorf("%s: url(%s) points to a file that is not in static/", p, ref)
				continue
			}
			if "/static/"+ref != want {
				t.Errorf("%s: url(%s), want url(%s)", p, ref, strings.TrimPrefix(want, "/static/"))
			}
			used[name] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	fonts, err := fs.Glob(staticFS, "static/fonts/*.woff2")
	if err != nil {
		t.Fatal(err)
	}
	if len(fonts) == 0 {
		t.Fatal("no fonts in static/fonts")
	}
	for _, f := range fonts {
		if name := strings.TrimPrefix(f, "static/"); !used[name] {
			t.Errorf("%s is embedded but no @font-face uses it", name)
		}
	}
	for _, lic := range []string{"static/fonts/Fraunces-OFL.txt", "static/fonts/WorkSans-OFL.txt"} {
		b, err := staticFS.ReadFile(lic)
		if err != nil {
			t.Errorf("font license missing: %v", err)
			continue
		}
		if !bytes.Contains(b, []byte("SIL Open Font License, Version 1.1")) {
			t.Errorf("%s is not the SIL OFL 1.1", lic)
		}
	}
}

func TestAssetsURL(t *testing.T) {
	a, err := newAssets()
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.url("app.css")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^/static/app\.css\?v=[0-9a-f]{8}$`).MatchString(got) {
		t.Errorf("url(app.css) = %q, want /static/app.css?v=<8 hex>", got)
	}
	again, _ := a.url("app.css")
	other, _ := a.url("tokens.css")
	if again != got || strings.TrimPrefix(other, "/static/tokens.css") == strings.TrimPrefix(got, "/static/app.css") {
		t.Errorf("versions are not stable per file: %q, %q, %q", got, again, other)
	}
	if _, err := a.url("nao-existe.css"); err == nil {
		t.Error("url accepted an unknown file")
	}
}

// Pages whose single column is narrower than the container center it, so it
// lines up with the header and footer on desktop (SPEC §11.3, #157).
func TestNarrowColumnsAreCentered(t *testing.T) {
	css, err := staticFS.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(templateFS, "templates/pages/*.html")
	if err != nil {
		t.Fatal(err)
	}
	var pages []string
	for _, name := range files {
		b, err := templateFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, string(b))
	}
	for _, selector := range []string{".admin", ".profile", ".dish-page", ".stats-page", ".dishes-page", ".meal-page", ".my-reviews-page", ".invites-page"} {
		t.Run(selector, func(t *testing.T) {
			class := regexp.MustCompile(`class="([^"]* )?` + strings.TrimPrefix(selector, ".") + `[ "]`)
			if !slices.ContainsFunc(pages, func(p string) bool { return class.MatchString(p) }) {
				t.Errorf("no page has the class %s", selector)
			}
			m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(selector) + ` \{([^}]*)\}`).FindSubmatch(css)
			if m == nil {
				t.Fatalf("app.css has no %s rule", selector)
			}
			body := string(m[1])
			if !strings.Contains(body, "max-width:") || !strings.Contains(body, "margin-inline: auto;") {
				t.Errorf("%s { %s } is not a centered narrow column", selector, strings.TrimSpace(body))
			}
		})
	}
}
