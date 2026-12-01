package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// Inline styles and scripts would be blocked by the CSP (style-src 'self').
func TestTemplatesHaveNoInlineStyleOrScript(t *testing.T) {
	inline := regexp.MustCompile(`(?i)\sstyle=|<style|<script>|\son[a-z]+=`)
	err := fs.WalkDir(templateFS, "templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := templateFS.ReadFile(p)
		if err != nil {
			return err
		}
		if m := inline.Find(b); m != nil {
			t.Errorf("%s: inline %q is blocked by the CSP; use app.css", p, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNotFoundPage(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestServer(t).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nao-existe", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<html lang="pt-BR">`,
		"<title>Página não encontrada · ruboxd</title>",
		`<a href="` + testSourceURL + `">Código-fonte</a>`,
		"Projeto independente, sem vínculo com a UFES.",
		`<body class="plain">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("404 page is missing %q", want)
		}
	}
	if strings.Contains(body, `class="nav-bottom"`) {
		t.Error("404 page shows the navigation")
	}
	staticLink := regexp.MustCompile(`href="(/static/app\.css\?v=[0-9a-f]{8})"`).FindStringSubmatch(body)
	if staticLink == nil {
		t.Fatal("404 page does not link app.css with a version")
	}

	// The versioned link is served and cacheable for good.
	rec = httptest.NewRecorder()
	newTestServer(t).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, staticLink[1], nil))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") {
		t.Errorf("GET %s = %d %q, want 200 text/css", staticLink[1], rec.Code, rec.Header().Get("Content-Type"))
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("versioned static Cache-Control = %q, want immutable", cc)
	}
}

func TestAppLayout(t *testing.T) {
	srv := newTestServer(t)
	if err := srv.tpl.addPage("teste", `{{define "main"}}<p>{{.Data}}</p>{{end}}`); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	p := Page{Title: "Pratos", Nav: "pratos", User: &User{Username: "ana.l"}, Data: "<b>escapado</b>"}
	if err := srv.tpl.render(rec, http.StatusOK, "teste", p); err != nil {
		t.Fatal(err)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<a href="/pratos" aria-current="page">Pratos</a>`,                     // top bar
		`<a href="/pratos" aria-current="page"><svg`,                           // bottom bar
		`<a class="avatar" href="/perfil" aria-label="Perfil de ana.l">an</a>`, // initials
		`<p>&lt;b&gt;escapado&lt;/b&gt;</p>`,                                   // html/template escapes
		`<a href="` + testSourceURL + `">Código-fonte</a>`,                     // AGPL-3.0 §13
		`<a class="skip" href="#conteudo">Pular para o conteúdo</a>`,           // keyboard users
	} {
		if !strings.Contains(body, want) {
			t.Errorf("layout is missing %q", want)
		}
	}
	if n := strings.Count(body, `aria-current="page"`); n != 2 {
		t.Errorf("aria-current appears %d times, want 2 (top and bottom bars)", n)
	}
	if strings.Contains(body, `class="plain"`) {
		t.Error("app page rendered as plain")
	}
}

func TestRenderErrors(t *testing.T) {
	srv := newTestServer(t)
	if err := srv.tpl.addPage("sem-main", `<p>oi</p>`); err == nil {
		t.Error("addPage accepted a page without \"main\"")
	}
	if err := srv.tpl.addPage("estatico-errado", `{{define "main"}}{{static "nao-existe.css"}}{{end}}`); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if err := srv.tpl.render(rec, http.StatusOK, "estatico-errado", Page{}); err == nil {
		t.Error("render accepted an unknown static file")
	}
	if rec.Body.Len() != 0 || rec.Code != http.StatusOK || len(rec.Header()) != 0 {
		t.Error("a failed render wrote part of the response")
	}
	if err := srv.tpl.render(rec, http.StatusOK, "nao-existe", Page{}); err == nil {
		t.Error("render accepted an unknown page")
	}
}

func TestInitials(t *testing.T) {
	for in, want := range map[string]string{"ana.l": "an", "leo_ec": "le", "a.b": "ab", "x": "x", "._": ".", "": ""} {
		if got := initials(in); got != want {
			t.Errorf("initials(%q) = %q, want %q", in, got, want)
		}
	}
}
