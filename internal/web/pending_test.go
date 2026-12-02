package web

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/shoui000/ruboxd/internal/reviews"
)

// pendingSetup: leo_ec reports frango in place of the lunch's dessert.
func pendingSetup(t *testing.T) (f loginFixture, ana, leo *http.Cookie, id int64) {
	t.Helper()
	f = newLoginFixture(t)
	f.seedToday(t)
	leoID := f.signUpLeo(t)
	id, err := f.reviews.Save(context.Background(), leoID, 1, reviews.Input{VersionID: 2, RatingX2: 5, Comment: "Não tinha <b>sobremesa</b>.", Different: true,
		Served: []reviews.ServedItem{{Component: "prato_principal", Text: "Frango grelhado"}, {Component: "sobremesa", Text: "Pudim", RatingX2: 8}}})
	if err != nil {
		t.Fatal(err)
	}
	return f, f.signIn(t, "ana.l", anaPassword), f.signIn(t, "leo_ec", leoPassword), id
}

func (f loginFixture) postDecision(t *testing.T, cookie *http.Cookie, id, action string, withCSRF bool) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"acao": {action}}
	if withCSRF {
		m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(f.get(t, cookie, "/perfil").Body.String())
		if m == nil {
			t.Fatal("no csrf_token")
		}
		form.Set("csrf_token", html.UnescapeString(m[1]))
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/pendentes/"+id, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func TestAdminPendingPage(t *testing.T) {
	f, ana, leo, id := pendingSetup(t)
	rec := f.get(t, ana, "/admin/pendentes")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	page := flat(rec.Body.String())
	for _, want := range []string{
		`<a href="/admin/pendentes" aria-current="page">Pendentes (1)</a><a href="/admin/usuarios">Usuários</a>`,
		`<strong>leo_ec</strong> · <a href="/refeicoes/1">almoço de 1 dez.</a>`,
		`★ 2,5`,
		`<th scope="col">Cardápio (v2)</th>`,
		`<tr><th scope="row">Prato principal</th><td>Frango grelhado</td><td>Frango grelhado</td></tr>`,
		`<tr><th scope="row">Sobremesa</th><td><script>alert(1)</script></td><td class="differs"><strong>Pudim</strong></td></tr>`,
		`value="validar">Validar com o que foi relatado</button>`,
		`value="promover">Promover a cardápio oficial e validar</button>`,
		`value="invalidar">Invalidar</button>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if raw := rec.Body.String(); strings.Contains(raw, "<b>sobremesa</b>") || strings.Contains(raw, "<script>alert") {
		t.Error("a comment or dish name was not escaped")
	}
	if !strings.Contains(flat(f.get(t, ana, "/admin/usuarios").Body.String()), `<a href="/admin/pendentes">Pendentes (1)</a><a href="/admin/usuarios" aria-current="page">Usuários</a>`) {
		t.Error("the Usuários tab does not count the pending reviews")
	}
	// Only admins.
	if code := f.get(t, leo, "/admin/pendentes").Code; code != http.StatusForbidden {
		t.Errorf("a user sees Pendentes: %d", code)
	}
	if code := f.postDecision(t, leo, strconv.FormatInt(id, 10), "validar", true).Code; code != http.StatusForbidden {
		t.Errorf("a user decides: %d", code)
	}
}

func TestAdminDecide(t *testing.T) {
	for _, tt := range []struct{ action, status string }{{"validar", "valid"}, {"invalidar", "invalid"}, {"promover", "valid"}} {
		t.Run(tt.action, func(t *testing.T) {
			f, ana, _, id := pendingSetup(t)
			if code := f.postDecision(t, ana, strconv.FormatInt(id, 10), tt.action, false).Code; code != http.StatusForbidden {
				t.Errorf("without CSRF = %d, want 403", code)
			}
			rec := f.postDecision(t, ana, strconv.FormatInt(id, 10), tt.action, true)
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/pendentes" {
				t.Fatalf("decide = %d to %q", rec.Code, rec.Header().Get("Location"))
			}
			if n := f.countRows(t, `SELECT COUNT(*) FROM reviews WHERE id = ? AND status = ?`, id, tt.status); n != 1 {
				t.Errorf("review is not %s", tt.status)
			}
			wantVersions := 0
			if tt.action == "promover" {
				wantVersions = 1
			}
			if n := f.countRows(t, `SELECT COUNT(*) FROM menu_versions WHERE source = 'report' AND is_current = 1`); n != wantVersions {
				t.Errorf("%d current report versions, want %d", n, wantVersions)
			}
			if !strings.Contains(f.get(t, ana, "/admin/pendentes").Body.String(), "Nenhuma avaliação pendente.") {
				t.Error("the decided review is still listed")
			}
			// Deciding again (another admin was faster) just goes back.
			if rec := f.postDecision(t, ana, strconv.FormatInt(id, 10), tt.action, true); rec.Code != http.StatusSeeOther {
				t.Errorf("deciding again = %d", rec.Code)
			}
		})
	}
	f, ana, _, id := pendingSetup(t)
	if code := f.postDecision(t, ana, strconv.FormatInt(id, 10), "apagar", true).Code; code != http.StatusBadRequest {
		t.Errorf("unknown action = %d, want 400", code)
	}
	for _, bad := range []string{"999", "abc"} {
		if code := f.postDecision(t, ana, bad, "validar", true).Code; code != http.StatusNotFound {
			t.Errorf("review %s = %d, want 404", bad, code)
		}
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM menu_versions WHERE source = 'report'`); n != 0 {
		t.Errorf("%d report versions without a promotion", n)
	}
}
