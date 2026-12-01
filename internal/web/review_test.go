package web

import (
	"context"
	"html"
	"net/http"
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
