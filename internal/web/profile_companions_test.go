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

// companionProfileSetup: three lunches (1 dez., 30 nov., 29 nov.). leo_ec
// ate with ana.l on 1 dez., alone on 30 nov. and with 2 people without an
// account on 29 nov.; bia_m tagged leo_ec on 1 dez. and 29 nov.
func companionProfileSetup(t *testing.T) (loginFixture, *http.Cookie) {
	t.Helper()
	f := newLoginFixture(t)
	leo := f.signUpLeo(t)
	f.seedMeals(t, 3)
	at := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (50, 'bia_m', 'x', 'user', ?)`, at)
	f.exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, extra_companions, created_at, updated_at) VALUES
		(1, ?1, 1, 1, 7, 0, ?2, ?2), (2, ?1, 2, 2, 5, 0, ?2, ?2), (5, ?1, 3, 3, 6, 2, ?2, ?2),
		(3, 50, 1, 1, 8, 0, ?2, ?2), (4, 50, 3, 3, 8, 0, ?2, ?2)`, leo, at)
	// On 1 dez. leo_ec also tagged bia_m back: still one meal with her.
	f.exec(`INSERT INTO review_companions (review_id, user_id) VALUES (1, 1), (1, 50), (3, ?1), (4, ?1)`, leo)
	return f, f.signIn(t, "leo_ec", leoPassword)
}

func (f loginFixture) postUntag(t *testing.T, cookie *http.Cookie, review string, withCSRF bool) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{}
	if withCSRF {
		form.Set("csrf_token", f.csrfFor(t, cookie))
	}
	req := httptest.NewRequest(http.MethodPost, "/marcacoes/"+review+"/desmarcar", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func TestProfileCompanions(t *testing.T) {
	f, leo := companionProfileSetup(t)
	body := compactHTML(f.get(t, leo, "/perfil").Body.String())
	for _, want := range []string{
		"<dt>acompanhado</dt><dd>67%</dd>", // 2 of 3
		`<h2 id="marcacoes-titulo">Te marcaram</h2>`,
		`<span><strong>bia_m</strong> almoçou com você<br><span class="muted small">almoço de 1 dez.</span></span><form method="post" action="/marcacoes/3/desmarcar">`,
		`aria-label="Não estava no almoço de 29 nov. com bia_m">Não estava</button>`,
		`<li><strong>bia_m</strong><span class="bar" aria-hidden="true"><span class="bar-100"></span></span><span class="muted small">2 vezes</span></li>`,
		`<li><strong>ana.l</strong><span class="bar" aria-hidden="true"><span class="bar-50"></span></span><span class="muted small">1 vez</span></li>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("profile lacks %q", want)
		}
	}
	if strings.Index(body, "almoço de 1 dez.") > strings.Index(body, "almoço de 29 nov.") {
		t.Error("tags are not newest first")
	}
	if strings.Contains(body, "style=") {
		t.Error("inline style: the CSP blocks it")
	}
	// An invalidated review counts neither way: 1 of 2.
	f.exec(`UPDATE reviews SET status = 'invalid' WHERE id = 5`)
	if body := compactHTML(f.get(t, leo, "/perfil").Body.String()); !strings.Contains(body, "<dt>acompanhado</dt><dd>50%</dd>") {
		t.Error("the invalidated review still counts")
	}
}

func TestProfileWithoutCompanions(t *testing.T) {
	f := newLoginFixture(t)
	f.signUpLeo(t)
	body := compactHTML(f.get(t, f.signIn(t, "leo_ec", leoPassword), "/perfil").Body.String())
	if !strings.Contains(body, "<dt>acompanhado</dt><dd>–</dd>") || strings.Contains(body, "Te marcaram") || strings.Contains(body, "Com quem mais comeu") {
		t.Error("a profile without reviews should show – and no companion sections")
	}
}

func TestUntagFromProfile(t *testing.T) {
	f, leo := companionProfileSetup(t)
	if rec := f.postUntag(t, leo, "3", false); rec.Code != http.StatusForbidden {
		t.Errorf("without CSRF = %d, want 403", rec.Code)
	}
	rec := f.postUntag(t, leo, "3", true)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/perfil#marcacoes" {
		t.Fatalf("untag = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	body := html.UnescapeString(f.get(t, leo, "/perfil").Body.String())
	if strings.Contains(body, "/marcacoes/3/desmarcar") || !strings.Contains(body, "/marcacoes/4/desmarcar") {
		t.Error("the untagged review is still listed, or the other one went too")
	}
	if !strings.Contains(f.logs.String(), "companion tag removed") {
		t.Error("no log of the untag")
	}
	for _, review := range []string{"3", "1", "999", "abc"} { // again, own review, missing, bad id
		if code := f.postUntag(t, leo, review, true).Code; code != http.StatusNotFound {
			t.Errorf("untag %s = %d, want 404", review, code)
		}
	}
}

// compactHTML unescapes body and drops the whitespace between tags.
func compactHTML(body string) string {
	return regexp.MustCompile(`>\s+<`).ReplaceAllString(html.UnescapeString(body), "><")
}
