package web

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func (f loginFixture) postMerge(t *testing.T, cookie *http.Cookie, keep, gone string, withCSRF bool) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"fica": {keep}, "sai": {gone}}
	if withCSRF {
		m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(f.get(t, cookie, "/perfil").Body.String())
		if m == nil {
			t.Fatal("no csrf_token")
		}
		form.Set("csrf_token", html.UnescapeString(m[1]))
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/pratos/juntar", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func TestAdminMergeDishes(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t) // dish 1 frango (12-01 lunch), dish 2 <script> (dessert)
	f.signUpLeo(t)
	at := time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)
	h := make([]byte, 32)
	h[0] = 9
	f.exec(`INSERT INTO dishes (id, norm_key, display_name, created_at) VALUES (3, 'file de frango', 'Filé de frango', ?)`, at)
	f.exec(`INSERT INTO meals (id, date, kind, notice) VALUES (3, '2026-11-30', 'almoco', '')`)
	f.exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (3, 3, 1, ?, 'html', ?, ?, 1)`, h, at, at)
	f.exec(`INSERT INTO menu_items (menu_version_id, component, dish_id, position, tags) VALUES (3, 'prato_principal', 3, 0, '[]')`)
	ana, leo := f.signIn(t, "ana.l", anaPassword), f.signIn(t, "leo_ec", leoPassword)

	page := flat(f.get(t, ana, "/admin/pratos").Body.String())
	for _, want := range []string{
		`<a href="/admin/pratos" aria-current="page">Pratos</a>`,
		`<option value="3">Filé de frango (1)</option>`,
		`<option value="1">Frango grelhado (1)</option>`,
		"3 pratos.",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("Pratos tab lacks %q", want)
		}
	}
	if strings.Contains(f.get(t, ana, "/admin/pratos").Body.String(), "<script>alert") {
		t.Error("a dish name was not escaped")
	}

	confirm := flat(f.get(t, ana, "/admin/pratos/juntar?fica=1&sai=3").Body.String())
	if !strings.Contains(confirm, "<strong>Filé de frango</strong> (1 cardápio) passa a ser <strong>Frango grelhado</strong> (1 cardápio).") ||
		!strings.Contains(confirm, `<input type="hidden" name="fica" value="1"><input type="hidden" name="sai" value="3">`) {
		t.Error("the confirmation is wrong")
	}
	for _, q := range []string{"fica=1&sai=1", "fica=1", "fica=x&sai=3"} {
		rec := f.get(t, ana, "/admin/pratos/juntar?"+q)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/pratos?erro=par" {
			t.Errorf("%s = %d to %q", q, rec.Code, rec.Header().Get("Location"))
		}
	}
	if !strings.Contains(f.get(t, ana, "/admin/pratos?erro=par").Body.String(), "Escolha dois pratos diferentes.") {
		t.Error("the pair error is not shown")
	}
	if code := f.get(t, ana, "/admin/pratos/juntar?fica=1&sai=99").Code; code != http.StatusNotFound {
		t.Errorf("unknown dish = %d, want 404", code)
	}

	// Only admins, and only with CSRF.
	if code := f.get(t, leo, "/admin/pratos").Code; code != http.StatusForbidden {
		t.Errorf("a user sees Pratos: %d", code)
	}
	if code := f.postMerge(t, leo, "1", "3", true).Code; code != http.StatusForbidden {
		t.Errorf("a user merges: %d", code)
	}
	if code := f.postMerge(t, ana, "1", "3", false).Code; code != http.StatusForbidden {
		t.Errorf("without CSRF = %d", code)
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM dishes WHERE id = 3`); n != 1 {
		t.Fatal("a refused merge changed the dishes")
	}

	rec := f.postMerge(t, ana, "1", "3", true)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/pratos/1" {
		t.Fatalf("merge = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM dishes WHERE id = 3`); n != 0 {
		t.Error("the absorbed dish is still there")
	}
	// The dish page lists the absorbed name (#134) and both lunches.
	dish := flat(f.get(t, ana, "/pratos/1").Body.String())
	if !strings.Contains(dish, `<p class="muted lede">Também aparece como: Filé de frango</p>`) || !strings.Contains(dish, "<strong>30 nov.</strong>") {
		t.Error("the dish page does not show the merge")
	}
}
