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

// The fonts come from this site, never from Google Fonts (SPEC §11.1): the
// layout does not reference Google, the CSP would block it anyway, and the
// fonts the layout preloads are served by /static as font/woff2.
func TestLayoutServesOwnFonts(t *testing.T) {
	srv := newTestServer(t)
	rec := httptest.NewRecorder()
	// The 404 page is rendered with the base layout like every other page.
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nao-existe", nil))
	body := rec.Body.String()
	csp := rec.Header().Get("Content-Security-Policy")
	for _, google := range []string{"fonts.googleapis.com", "fonts.gstatic.com", "googleapis", "gstatic"} {
		if strings.Contains(body, google) {
			t.Errorf("layout references %s", google)
		}
		if strings.Contains(csp, google) {
			t.Errorf("CSP %q allows %s", csp, google)
		}
	}
	for _, want := range []string{"style-src 'self';", "font-src 'self';"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q lacks %q", csp, want)
		}
	}

	preload := regexp.MustCompile(`<link rel="preload" href="(/static/fonts/[^"]+\.woff2\?v=[0-9a-f]{8})" as="font" type="font/woff2" crossorigin>`)
	links := preload.FindAllStringSubmatch(body, -1)
	if len(links) != 2 {
		t.Fatalf("layout preloads %d fonts, want 2", len(links))
	}
	for _, l := range links {
		t.Run(l[1], func(t *testing.T) {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, html.UnescapeString(l[1]), nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if got := rec.Header().Get("Content-Type"); got != "font/woff2" {
				t.Errorf("Content-Type = %q, want font/woff2", got)
			}
			if !strings.HasPrefix(rec.Body.String(), "wOF2") {
				t.Error("body is not a WOFF2 file")
			}
			if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
				t.Errorf("Cache-Control = %q, want a year", got)
			}
		})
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
