package web

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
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
	}{
		{"/static/tokens.css", http.StatusOK, "public, max-age=300"},
		{"/static/tokens.css?v=abc", http.StatusOK, "public, max-age=31536000, immutable"},
		{"/static/", http.StatusNotFound, ""},
		{"/static/nao-existe.css", http.StatusNotFound, ""},
		{"/static/../render.go", http.StatusNotFound, ""},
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
		})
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
	for _, selector := range []string{".admin", ".profile", ".dish-page", ".stats-page"} {
		t.Run(selector, func(t *testing.T) {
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
