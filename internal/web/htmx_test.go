package web

import (
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestHTMXIsPinned(t *testing.T) {
	if !regexp.MustCompile(`^https://cdn\.jsdelivr\.net/npm/htmx\.org@\d+\.\d+\.\d+/dist/htmx\.min\.js$`).MatchString(htmxSrc) {
		t.Errorf("htmxSrc %q is not an exact version", htmxSrc)
	}
	if !regexp.MustCompile(`^sha384-[A-Za-z0-9+/]{64}$`).MatchString(htmxIntegrity) {
		t.Errorf("htmxIntegrity %q is not a sha384 SRI hash", htmxIntegrity)
	}
}

func TestLayoutLoadsHTMXWithSRI(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestServer(t).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nao-existe", nil))
	// html/template writes "+" as "&#43;" in attributes; the browser decodes
	// it back before checking the integrity.
	body := html.UnescapeString(rec.Body.String())
	want := `<script src="` + htmxSrc + `" integrity="` + htmxIntegrity + `" crossorigin="anonymous" defer></script>`
	if !strings.Contains(body, want) {
		t.Errorf("layout lacks %s", want)
	}
	// htmx would otherwise inject a <style> (blocked by the CSP) and could eval.
	if !strings.Contains(body, `"includeIndicatorStyles":false`) || !strings.Contains(body, `"allowEval":false`) {
		t.Error("htmx-config does not turn off indicator styles and eval")
	}

	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self' "+htmxSrc+";") {
		t.Errorf("CSP %q does not allow exactly the pinned htmx", csp)
	}
	for _, bad := range []string{"unsafe-inline", "unsafe-eval", "script-src 'self' https://cdn.jsdelivr.net;"} {
		if strings.Contains(csp, bad) {
			t.Errorf("CSP allows %q", bad)
		}
	}
}

func TestLayoutSendsCSRFToHTMX(t *testing.T) {
	srv := newTestServer(t)
	if err := srv.tpl.addPage("vazia", `{{define "main"}}{{end}}`); err != nil {
		t.Fatal(err)
	}
	render := func(p Page) string {
		rec := httptest.NewRecorder()
		if err := srv.tpl.render(rec, http.StatusOK, "vazia", p); err != nil {
			t.Fatal(err)
		}
		return rec.Body.String()
	}
	with := render(Page{CSRF: "tok-123_abc"})
	if !strings.Contains(with, `hx-headers='{"X-CSRF-Token": "tok-123_abc"}'`) {
		t.Errorf("body lacks the CSRF header for htmx:\n%s", with[:min(len(with), 2000)])
	}
	if strings.Contains(render(Page{}), "hx-headers") {
		t.Error("hx-headers rendered without a session token")
	}
	// A hostile value cannot break out of the attribute.
	evil := render(Page{CSRF: `x'><script>alert(1)</script>`})
	if strings.Contains(evil, "<script>alert(1)") {
		t.Error("CSRF value was not escaped")
	}
}
