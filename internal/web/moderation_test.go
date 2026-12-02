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

// moderationSetup: the Today seed plus leo_ec's commented lunch review
// (id 2). Returns ana.l's (admin) and leo_ec's sessions.
func moderationSetup(t *testing.T) (f loginFixture, ana, leo *http.Cookie) {
	t.Helper()
	f = newLoginFixture(t)
	f.seedToday(t)
	leoID := f.signUpLeo(t)
	at := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, comment, created_at, updated_at) VALUES (2, ?, 1, 2, 3, 'Frango <b>cru</b>.', ?, ?)`, leoID, at, at)
	f.exec(`INSERT INTO review_likes (review_id, user_id, created_at) VALUES (2, 1, ?)`, at)
	return f, f.signIn(t, "ana.l", anaPassword), f.signIn(t, "leo_ec", leoPassword)
}

// postModerate sends the moderation form of review id with the given action.
func (f loginFixture) postModerate(t *testing.T, cookie *http.Cookie, id, action, reason string, withCSRF bool) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"acao": {action}, "motivo": {reason}}
	if withCSRF {
		m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(f.get(t, cookie, "/perfil").Body.String())
		if m == nil {
			t.Fatal("no csrf_token")
		}
		form.Set("csrf_token", html.UnescapeString(m[1]))
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/avaliacoes/"+id, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func (f loginFixture) countRows(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := f.db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTodayLinksToModerationOnlyForAdmins(t *testing.T) {
	f, ana, leo := moderationSetup(t)
	link := `<a class="review-moderate" href="/admin/avaliacoes/2" aria-label="Moderar a avaliação de leo_ec">Moderar</a>`
	if body := html.UnescapeString(f.get(t, ana, "/?refeicao=almoco").Body.String()); !strings.Contains(body, link) {
		t.Error("the admin's Today page lacks the Moderar link")
	}
	if body := f.get(t, leo, "/?refeicao=almoco").Body.String(); strings.Contains(body, "/admin/avaliacoes/") {
		t.Error("a regular user's Today page links to moderation")
	}
}

func TestModeratePage(t *testing.T) {
	f, ana, leo := moderationSetup(t)
	rec := f.get(t, ana, "/admin/avaliacoes/2")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := regexp.MustCompile(`>\s+<`).ReplaceAllString(html.UnescapeString(rec.Body.String()), "><")
	for _, want := range []string{
		`<a class="back" href="/?dia=2026-12-01&refeicao=almoco">`,
		"<h1>Avaliação de leo_ec</h1>", "Almoço de 1 dez. · ★ 1,5", "<blockquote>“Frango <b>cru</b>.”</blockquote>",
		`<form class="card moderate" method="post" action="/admin/avaliacoes/2"><input type="hidden" name="csrf_token"`,
		`name="motivo"`,
		`<button class="btn btn-block" type="submit" name="acao" value="comentario">Apagar comentário</button>`,
		`<button class="btn btn-block btn-danger" type="submit" name="acao" value="avaliacao">Apagar avaliação</button>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(rec.Body.String(), "<b>cru</b>") {
		t.Error("the comment is not escaped")
	}
	// Ana's own review has no comment: only the whole review can go.
	body = html.UnescapeString(f.get(t, ana, "/admin/avaliacoes/1").Body.String())
	if !strings.Contains(body, "Sem comentário.") || strings.Contains(body, `value="comentario"`) {
		t.Error("a review without comment offers to delete the comment")
	}
	// The way back is the meal of the review, here a dinner.
	f.exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (3, 1, 2, 2, 8, ?1, ?1)`, time.Date(2026, 12, 1, 22, 0, 0, 0, time.UTC))
	if body := html.UnescapeString(f.get(t, ana, "/admin/avaliacoes/3").Body.String()); !strings.Contains(body, `href="/?dia=2026-12-01&refeicao=jantar"`) || !strings.Contains(body, "Jantar de 1 dez.") {
		t.Error("the dinner review's page does not lead back to the dinner")
	}
	if code := f.get(t, leo, "/admin/avaliacoes/2").Code; code != http.StatusForbidden {
		t.Errorf("regular user = %d, want 403", code)
	}
	for _, path := range []string{"/admin/avaliacoes/999", "/admin/avaliacoes/abc"} {
		if code := f.get(t, ana, path).Code; code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, code)
		}
	}
}

func TestModerateRefuses(t *testing.T) {
	f, ana, leo := moderationSetup(t)
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
		id     string
		action string
		reason string
		csrf   bool
		want   int
	}{
		{"without CSRF", ana, "2", "avaliacao", "spam", false, http.StatusForbidden},
		{"regular user", leo, "2", "avaliacao", "spam", true, http.StatusForbidden},
		{"missing review", ana, "999", "avaliacao", "spam", true, http.StatusNotFound},
		{"unknown action", ana, "2", "tudo", "spam", true, http.StatusBadRequest},
		{"no reason", ana, "2", "comentario", "  ", true, http.StatusUnprocessableEntity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if rec := f.postModerate(t, tc.cookie, tc.id, tc.action, tc.reason, tc.csrf); rec.Code != tc.want {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM reviews WHERE id = 2 AND comment <> ''`); n != 1 {
		t.Error("a refused request changed the review")
	}
	rec := f.postModerate(t, ana, "2", "comentario", "", true)
	body := html.UnescapeString(rec.Body.String())
	if !strings.Contains(body, "Escreva o motivo, com até 500 caracteres.") || !strings.Contains(body, "Avaliação de leo_ec") {
		t.Error("the error page lacks the message or the review")
	}
}

func TestModerateDeleteComment(t *testing.T) {
	f, ana, _ := moderationSetup(t)
	rec := f.postModerate(t, ana, "2", "comentario", "Ofensivo.", true)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?dia=2026-12-01&refeicao=almoco" {
		t.Fatalf("delete comment = %d to %q, want 303 to the meal", rec.Code, rec.Header().Get("Location"))
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM reviews WHERE id = 2 AND comment = '' AND rating_x2 = 3`); n != 1 {
		t.Error("the comment is still there, or the rating went with it")
	}
	if !strings.Contains(f.logs.String(), "review comment deleted") || strings.Contains(f.logs.String(), "Ofensivo") {
		t.Errorf("log should record the deletion without the reason:\n%s", f.logs)
	}
	// Nothing left to delete: no second log line.
	f.postModerate(t, ana, "2", "comentario", "de novo", true)
	if n := strings.Count(f.logs.String(), "review comment deleted"); n != 1 {
		t.Errorf("%d log lines for one deletion", n)
	}
}

func TestModerateDeleteReview(t *testing.T) {
	f, ana, _ := moderationSetup(t)
	rec := f.postModerate(t, ana, "2", "avaliacao", "Spam.", true)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?dia=2026-12-01&refeicao=almoco" {
		t.Fatalf("delete review = %d to %q, want 303 to the meal", rec.Code, rec.Header().Get("Location"))
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM reviews WHERE id = 2`) + f.countRows(t, `SELECT COUNT(*) FROM review_likes WHERE review_id = 2`); n != 0 {
		t.Error("the review or its likes are still there")
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM audit_log WHERE action = 'review.delete' AND target_id = 2`); n != 1 {
		t.Errorf("audit entries = %d, want 1", n)
	}
	if !strings.Contains(f.logs.String(), "review deleted") {
		t.Errorf("no log of the deletion:\n%s", f.logs)
	}
	if body := f.get(t, ana, "/?refeicao=almoco").Body.String(); strings.Contains(body, "leo_ec") && strings.Contains(body, "cru") {
		t.Error("the Today page still shows the deleted review")
	}
}
