package web

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/reviews"
)

func TestReviewFormNew(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t) // ana.l already reviewed the lunch; leo_ec did not
	f.addUser(t)
	cookie := f.signIn(t, "leo_ec", leoPassword)
	rec := f.get(t, cookie, "/avaliar/1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := html.UnescapeString(rec.Body.String())
	for _, want := range []string{
		"almoço · ter, 1 dez.", "Como foi?",
		`href="/?dia=2026-12-01&refeicao=almoco" aria-label="Voltar"`,
		`href="/avaliar/1?versao=2" aria-current="true"`, "Versão 2 · atual", "alterada às 11:20 · Frango grelhado",
		"Versão 1", "publicada às 10:20",
		`<input type="hidden" name="versao" value="2">`,
		`name="nota" value="1" required>`,
		`name="prato-prato_principal-1"`,
		`<textarea name="comentario" rows="4" maxlength="2000"></textarea>`,
		"Enviar avaliação",
		`<form class="review-form" method="post" action="/avaliar/1">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("form lacks %q", want)
		}
	}
	if strings.Contains(body, " checked") && !strings.Contains(body, `value="" checked`) {
		t.Error("a new review has a rating checked")
	}
}

func TestReviewFormOtherVersionAndPrefill(t *testing.T) {
	ctx := context.Background()
	f := newLoginFixture(t)
	f.seedToday(t)
	cookie := f.signIn(t, "ana.l", anaPassword)
	admin, _ := f.users.ByUsername(ctx, "ana.l")

	// ?versao= picks version 1, which has no dishes.
	v1 := html.UnescapeString(f.get(t, cookie, "/avaliar/1?versao=1").Body.String())
	if !strings.Contains(v1, `<input type="hidden" name="versao" value="1">`) || strings.Contains(v1, "Prato a prato") {
		t.Error("?versao=1 did not select version 1")
	}
	// A version of another meal is ignored.
	if other := f.get(t, cookie, "/avaliar/1?versao=99").Body.String(); !strings.Contains(other, `name="versao" value="2"`) {
		t.Error("an unknown version was selected")
	}

	// The saved review fills the form.
	if _, err := f.reviews.Save(ctx, admin.ID, 1, reviews.Input{
		VersionID: 2, RatingX2: 7, Comment: "Frango <seco>",
		Dishes: []reviews.DishRating{{Component: "prato_principal", DishID: 1, RatingX2: 4}},
	}); err != nil {
		t.Fatal(err)
	}
	body := f.get(t, cookie, "/avaliar/1").Body.String()
	for _, want := range []string{
		`name="nota" value="7" checked required>`,
		`name="prato-prato_principal-1" value="4" checked>`,
		`<textarea name="comentario" rows="4" maxlength="2000">Frango &lt;seco&gt;</textarea>`,
		"Atualizar avaliação",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("prefilled form lacks %q", want)
		}
	}
}

func TestReviewFormUnavailable(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t)
	h := make([]byte, 32)
	h[0] = 7
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (3, 2, 1, ?, 'html', ?, ?, 1)`, h, at, at)
	cookie := f.signIn(t, "ana.l", anaPassword)

	tests := []struct {
		path     string
		wantCode int
		wantLoc  string
	}{
		{"/avaliar/2", http.StatusSeeOther, "/?dia=2026-12-01&refeicao=jantar"}, // dinner opens at 17:00
		{"/avaliar/99", http.StatusNotFound, ""},
		{"/avaliar/abc", http.StatusNotFound, ""},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := f.get(t, cookie, tt.path)
			if rec.Code != tt.wantCode || rec.Header().Get("Location") != tt.wantLoc {
				t.Errorf("GET %s = %d → %q, want %d → %q", tt.path, rec.Code, rec.Header().Get("Location"), tt.wantCode, tt.wantLoc)
			}
		})
	}
	if rec := f.get(t, nil, "/avaliar/1"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("without session = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestReviewFormRatingsFollowTheVersion(t *testing.T) {
	// The same dish is in versions 1 and 2. A rating saved with version 2
	// must not show up when the user looks at version 1.
	ctx := context.Background()
	f := newLoginFixture(t)
	f.seedToday(t)
	f.exec(`INSERT INTO menu_items (menu_version_id, component, dish_id, position) VALUES (1, 'prato_principal', 1, 0)`)
	cookie := f.signIn(t, "ana.l", anaPassword)
	admin, _ := f.users.ByUsername(ctx, "ana.l")
	if _, err := f.reviews.Save(ctx, admin.ID, 1, reviews.Input{
		VersionID: 2, RatingX2: 7, Dishes: []reviews.DishRating{{Component: "prato_principal", DishID: 1, RatingX2: 4}},
	}); err != nil {
		t.Fatal(err)
	}
	body := f.get(t, cookie, "/avaliar/1?versao=1").Body.String()
	if !strings.Contains(body, `name="prato-prato_principal-1"`) {
		t.Fatal("version 1 does not list the dish")
	}
	if strings.Contains(body, `name="prato-prato_principal-1" value="4" checked`) {
		t.Error("a rating of version 2 shows on version 1")
	}
}

// postReview submits form for meal with the session's CSRF token.
func (f loginFixture) postReview(t *testing.T, cookie *http.Cookie, mealID string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	page := f.get(t, cookie, "/").Body.String() // the Today page always has the token
	m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(page)
	if m != nil && !form.Has("csrf_token") {
		form.Set("csrf_token", html.UnescapeString(m[1]))
	}
	req := httptest.NewRequest(http.MethodPost, "/avaliar/"+mealID, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func TestSaveReview(t *testing.T) {
	ctx := context.Background()
	f := newLoginFixture(t)
	f.seedToday(t)
	f.addUser(t)
	cookie := f.signIn(t, "leo_ec", leoPassword)
	leo, _ := f.users.ByUsername(ctx, "leo_ec")

	rec := f.postReview(t, cookie, "1", url.Values{
		"versao": {"2"}, "nota": {"9"}, "comentario": {"Muito bom."},
		"prato-prato_principal-1": {"8"}, "prato-sobremesa-2": {""},
	})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?dia=2026-12-01&refeicao=almoco" {
		t.Fatalf("save = %d → %q, want 303 to the Today page", rec.Code, rec.Header().Get("Location"))
	}
	r, err := f.reviews.Mine(ctx, leo.ID, 1)
	if err != nil || r == nil {
		t.Fatalf("review not saved: %v", err)
	}
	if r.RatingX2 != 9 || r.Comment != "Muito bom." || r.VersionID != 2 || len(r.Dishes) != 1 || r.Dishes[0].RatingX2 != 8 {
		t.Errorf("saved = %+v", r)
	}

	// The Today page counts it.
	if body := f.get(t, cookie, "/").Body.String(); !strings.Contains(body, "média de 2 avaliações") {
		t.Error("the Today page does not count the new review")
	}

	// Editing: version 1, no dish ratings.
	if rec := f.postReview(t, cookie, "1", url.Values{"versao": {"1"}, "nota": {"4"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("edit = %d", rec.Code)
	}
	r, _ = f.reviews.Mine(ctx, leo.ID, 1)
	if r.RatingX2 != 4 || r.VersionID != 1 || len(r.Dishes) != 0 || r.Comment != "" {
		t.Errorf("edited = %+v", r)
	}
}

func TestSaveReviewErrors(t *testing.T) {
	tests := []struct {
		name    string
		form    url.Values
		wantMsg string
	}{
		{"no overall rating", url.Values{"versao": {"2"}, "comentario": {"sem nota"}, "prato-prato_principal-1": {"6"}}, msgReviewNoRating},
		{"overall rating out of range", url.Values{"versao": {"2"}, "nota": {"11"}}, msgReviewNoRating},
		{"comment too long", url.Values{"versao": {"2"}, "nota": {"6"}, "comentario": {strings.Repeat("a", 2001)}}, msgReviewComment},
		{"version of another meal", url.Values{"versao": {"3"}, "nota": {"6"}}, msgReviewMenuChanged},
		{"version that does not exist", url.Values{"versao": {"999"}, "nota": {"6"}}, msgReviewMenuChanged},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			f := newLoginFixture(t)
			f.seedToday(t)
			h := make([]byte, 32)
			h[0] = 7
			f.exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (3, 2, 1, ?, 'html', '2026-12-01 12:00:00+00:00', '2026-12-01 12:00:00+00:00', 1)`, h)
			f.addUser(t)
			cookie := f.signIn(t, "leo_ec", leoPassword)
			rec := f.postReview(t, cookie, "1", tt.form)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422", rec.Code)
			}
			body := html.UnescapeString(rec.Body.String())
			if !strings.Contains(body, tt.wantMsg) || !strings.Contains(body, `role="alert"`) {
				t.Errorf("page lacks %q", tt.wantMsg)
			}
			if c := tt.form.Get("comentario"); c != "" && len(c) < 100 && !strings.Contains(body, ">"+c+"</textarea>") {
				t.Error("the comment was not kept")
			}
			if tt.form.Get("prato-prato_principal-1") == "6" && !strings.Contains(body, `name="prato-prato_principal-1" value="6" checked`) {
				t.Error("the dish rating was not kept")
			}
			leo, _ := f.users.ByUsername(ctx, "leo_ec")
			if r, _ := f.reviews.Mine(ctx, leo.ID, 1); r != nil {
				t.Error("a rejected review was saved")
			}
		})
	}
}

func TestSaveReviewGuards(t *testing.T) {
	ctx := context.Background()
	f := newLoginFixture(t)
	f.seedToday(t)
	h := make([]byte, 32)
	h[0] = 7
	f.exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (3, 2, 1, ?, 'html', '2026-12-01 12:00:00+00:00', '2026-12-01 12:00:00+00:00', 1)`, h)
	f.addUser(t)
	cookie := f.signIn(t, "leo_ec", leoPassword)
	leo, _ := f.users.ByUsername(ctx, "leo_ec")

	// Dinner opens at 17:00: back to the Today page, nothing saved.
	if rec := f.postReview(t, cookie, "2", url.Values{"versao": {"3"}, "nota": {"6"}}); rec.Code != http.StatusSeeOther {
		t.Errorf("closed meal = %d, want 303", rec.Code)
	}
	if r, _ := f.reviews.Mine(ctx, leo.ID, 2); r != nil {
		t.Error("a review of a closed meal was saved")
	}
	// No CSRF token.
	if rec := f.postReview(t, cookie, "1", url.Values{"csrf_token": {"x"}, "versao": {"2"}, "nota": {"6"}}); rec.Code != http.StatusForbidden {
		t.Errorf("without CSRF = %d, want 403", rec.Code)
	}
	if r, _ := f.reviews.Mine(ctx, leo.ID, 1); r != nil {
		t.Error("a review was saved without CSRF")
	}
}

func TestFormRating(t *testing.T) {
	for in, want := range map[string]int{"": 0, "1": 1, "10": 10, "0": -1, "11": -1, "-3": -1, "abc": 0, "5.5": 0} {
		if got := formRating(in); got != want {
			t.Errorf("formRating(%q) = %d, want %d", in, got, want)
		}
	}
}

// The desktop layout (SPEC §11.3) splits the page in two columns with CSS
// only: the HTML keeps the mobile reading order, the review form holds both
// columns, and the photos section, with its own forms, stays outside it.
func TestReviewPageLayout(t *testing.T) {
	f, _, leo := moderationSetup(t)
	if rec := f.postPhoto(t, leo, "1", pngBytes(t), true); rec.Code != http.StatusSeeOther {
		t.Fatalf("upload = %d", rec.Code)
	}
	body := f.get(t, leo, "/avaliar/1").Body.String()

	order := []string{
		`<div class="review-layout">`,
		`<form class="review-form" method="post" action="/avaliar/1">`,
		`<div class="review-main">`,
		`<nav class="versions"`,
		`<p class="report-toggle">`,
		`<section class="card overall">`,
		`<section class="card dishes">`,
		`<div class="review-side">`,
		`<fieldset class="card companions">`,
		`name="comentario"`,
		`Atualizar avaliação</button>`,
		`</form>`,
		`<section class="card photos" id="fotos"`,
		`action="/fotos/`,
		`action="/avaliar/1/fotos"`,
	}
	last := -1
	for _, want := range order {
		i := strings.Index(body[last+1:], want)
		if i < 0 {
			t.Fatalf("after byte %d, the page lacks %q", last, want)
		}
		last += 1 + i
	}
	// No form nests in the review form: its first </form> closes it.
	start := strings.Index(body, `<form class="review-form"`)
	end := start + strings.Index(body[start:], `</form>`)
	if strings.Contains(body[start+1:end], "<form") {
		t.Error("a form is nested in the review form")
	}
}
