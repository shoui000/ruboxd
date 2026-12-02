package web

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// postLike sends the like form of review; extra holds more fields as
// name, value pairs.
func (f loginFixture) postLike(t *testing.T, cookie *http.Cookie, review string, withCSRF bool, extra ...string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{}
	for i := 0; i+1 < len(extra); i += 2 {
		form.Set(extra[i], extra[i+1])
	}
	if withCSRF {
		m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(f.get(t, cookie, "/perfil").Body.String())
		if m == nil {
			t.Fatal("no csrf_token")
		}
		form.Set("csrf_token", html.UnescapeString(m[1]))
	}
	req := httptest.NewRequest(http.MethodPost, "/avaliacoes/"+review+"/curtir", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func TestLikeOnToday(t *testing.T) {
	f, ana, leo := moderationSetup(t) // ana.l's review 1 and leo_ec's review 2 (liked by ana.l) on lunch
	page := regexp.MustCompile(`>\s+<`).ReplaceAllString(html.UnescapeString(f.get(t, leo, "/?refeicao=almoco").Body.String()), "><")
	for _, want := range []string{
		`<article class="review" id="avaliacao-1">`,
		`<form class="like-form" method="post" action="/avaliacoes/1/curtir">`,
		`<button class="like" type="submit" aria-pressed="false" aria-label="Curtir a avaliação de ana.l (0 curtidas)"><span aria-hidden="true">♡</span> 0</button>`,
		`<p class="likes muted small">1 curtida</p>`, // leo_ec's own review: no button
	} {
		if !strings.Contains(page, want) {
			t.Errorf("Today page lacks %q", want)
		}
	}
	if strings.Contains(page, `action="/avaliacoes/2/curtir"`) {
		t.Error("leo_ec can like his own review")
	}

	if rec := f.postLike(t, leo, "1", false); rec.Code != http.StatusForbidden {
		t.Errorf("without CSRF = %d, want 403", rec.Code)
	}
	rec := f.postLike(t, leo, "1", true)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?dia=2026-12-01&refeicao=almoco#avaliacao-1" {
		t.Fatalf("like = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	page = html.UnescapeString(f.get(t, leo, "/?refeicao=almoco").Body.String())
	if !strings.Contains(page, `class="like is-liked" type="submit" aria-pressed="true"`) || !strings.Contains(page, "♥</span> 1") {
		t.Error("the like does not show")
	}
	// Tapping again takes it back.
	f.postLike(t, leo, "1", true)
	if page := f.get(t, leo, "/?refeicao=almoco").Body.String(); strings.Contains(page, "is-liked") {
		t.Error("the second tap did not take the like back")
	}

	if code := f.postLike(t, leo, "2", true).Code; code != http.StatusForbidden {
		t.Errorf("liking own review = %d, want 403", code)
	}
	for _, id := range []string{"999", "abc"} {
		if code := f.postLike(t, ana, id, true).Code; code != http.StatusNotFound {
			t.Errorf("like %s = %d, want 404", id, code)
		}
	}
}

func TestProfileShowsLikes(t *testing.T) {
	f, _, leo := moderationSetup(t) // leo_ec's review 2 is liked by ana.l
	if body := html.UnescapeString(f.get(t, leo, "/perfil").Body.String()); !strings.Contains(body, "<span>validada · 1 curtida</span>") {
		t.Error("the profile lacks \"validada · 1 curtida\"")
	}
	for n, want := range map[int64]string{0: "", 1: " · 1 curtida", 3: " · 3 curtidas"} {
		if got := likesSuffix(n); got != want {
			t.Errorf("likesSuffix(%d) = %q, want %q", n, got, want)
		}
	}
}
