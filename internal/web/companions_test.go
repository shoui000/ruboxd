package web

import (
	"github.com/shoui000/ruboxd/internal/reviews"
	"github.com/shoui000/ruboxd/internal/scraper"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func normalized(body string) string {
	return regexp.MustCompile(`>\s+<`).ReplaceAllString(html.UnescapeString(body), "><")
}

func TestReviewFormCompanions(t *testing.T) {
	f, ana, leo := moderationSetup(t) // leo_ec reviewed lunch (meal 1)
	// A third user and a banned one; neither is a companion yet.
	f.exec(`INSERT INTO users (username, password_hash, role, created_at) VALUES ('bia_m', 'x', 'user', '2026-11-01')`)
	f.exec(`INSERT INTO users (username, password_hash, role, created_at, banned_at) VALUES ('caio', 'x', 'user', '2026-11-01', '2026-11-02')`)

	body := normalized(f.get(t, leo, "/avaliar/1").Body.String())
	for _, want := range []string{
		`<legend class="label">Almoçou com (opcional)</legend>`,
		`name="companhia_nova" value="" list="usuarios" placeholder="+ marcar pessoa"`,
		`<datalist id="usuarios"><option value="ana.l"><option value="bia_m"></datalist>`,
		`name="sem_conta" value="0" min="0" max="20"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("form lacks %q", want)
		}
	}

	rec := f.postReview(t, leo, "1", url.Values{"versao": {"2"}, "nota": {"6"}, "companhia_nova": {"@bia_m, ana.l"}, "sem_conta": {"2"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("save = %d\n%s", rec.Code, rec.Body)
	}
	body = normalized(f.get(t, leo, "/avaliar/1").Body.String())
	for _, want := range []string{
		`<label class="chip"><input type="checkbox" name="companhia" value="ana.l" checked><span>@ana.l</span></label>`,
		`value="bia_m" checked><span>@bia_m</span>`,
		`<datalist id="usuarios"></datalist>`, // everyone is tagged already
		`name="sem_conta" value="2"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("saved form lacks %q", want)
		}
	}
	// Unchecking a chip removes the person.
	if rec := f.postReview(t, leo, "1", url.Values{"versao": {"2"}, "nota": {"6"}, "companhia": {"bia_m"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("save = %d", rec.Code)
	}
	if body := f.get(t, leo, "/avaliar/1").Body.String(); strings.Contains(body, `value="ana.l" checked`) || !strings.Contains(body, `value="bia_m" checked`) {
		t.Error("unchecking ana.l did not remove her")
	}
	// Ana sees leo_ec among the suggestions (not herself).
	if body := normalized(f.get(t, ana, "/avaliar/1").Body.String()); !strings.Contains(body, `<option value="bia_m"><option value="leo_ec">`) || strings.Contains(body, `<option value="ana.l">`) {
		t.Error("ana.l's suggestions are wrong")
	}
	// The label follows the meal (SPEC §4).
	for kind, want := range map[scraper.Kind]string{scraper.Desjejum: "Tomou café com", scraper.Almoco: "Almoçou com", scraper.Jantar: "Jantou com"} {
		if companionsLabels[kind] != want {
			t.Errorf("label of %s = %q, want %q", kind, companionsLabels[kind], want)
		}
	}
}

func TestReviewFormCompanionErrors(t *testing.T) {
	f, _, leo := moderationSetup(t)
	f.exec(`INSERT INTO users (username, password_hash, role, created_at, banned_at) VALUES ('caio', 'x', 'user', '2026-11-01', '2026-11-02')`)
	for _, tc := range []struct {
		name  string
		form  url.Values
		want  string
		keeps string
	}{
		{"unknown and banned", url.Values{"companhia_nova": {"ninguem caio"}}, "Não achamos ninguem e caio entre as contas do site.", `value="ninguem caio"`},
		{"extra not a number", url.Values{"sem_conta": {"dois"}}, msgReviewExtra, `name="sem_conta" value="0"`},
		{"extra too big", url.Values{"sem_conta": {"21"}}, msgReviewExtra, `name="sem_conta" value="20"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.form.Set("versao", "2")
			tc.form.Set("nota", "6")
			tc.form.Set("comentario", "Mantém o texto.")
			rec := f.postReview(t, leo, "1", tc.form)
			body := html.UnescapeString(rec.Body.String())
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, tc.want) {
				t.Fatalf("status = %d, want 422 with %q", rec.Code, tc.want)
			}
			if !strings.Contains(body, tc.keeps) || !strings.Contains(body, "Mantém o texto.") {
				t.Errorf("the form lost what was typed (%q)", tc.keeps)
			}
		})
	}
}

func TestReviewFormTagDeclined(t *testing.T) {
	f, _, leo := moderationSetup(t)
	if rec := f.postReview(t, leo, "1", url.Values{"versao": {"2"}, "nota": {"6"}, "companhia_nova": {"ana.l"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("save = %d", rec.Code)
	}
	ana, err := f.users.ByUsername(t.Context(), "ana.l")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.reviews.Untag(t.Context(), ana.ID, 2); err != nil {
		t.Fatal(err)
	}
	rec := f.postReview(t, leo, "1", url.Values{"versao": {"2"}, "nota": {"6"}, "companhia_nova": {"ana.l"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(html.UnescapeString(rec.Body.String()), "ana.l disse que não estava nesta refeição.") {
		t.Errorf("tagging again = %d, want 422 with the decline", rec.Code)
	}
}

func TestCompanionErrorPT(t *testing.T) {
	for _, tc := range []struct {
		unknown, declined []string
		want              string
	}{
		{[]string{"a"}, nil, "Não achamos a entre as contas do site."},
		{[]string{"a", "b", "c"}, nil, "Não achamos a, b e c entre as contas do site."},
		{nil, []string{"bia_m"}, "bia_m disse que não estava nesta refeição."},
		{[]string{"a"}, []string{"bia_m"}, "Não achamos a entre as contas do site. bia_m disse que não estava nesta refeição."},
	} {
		if got := companionErrorPT(&reviews.CompanionError{Unknown: tc.unknown, Declined: tc.declined}); got != tc.want {
			t.Errorf("companionErrorPT(%q, %q) = %q, want %q", tc.unknown, tc.declined, got, tc.want)
		}
	}
	for in, want := range map[string]int{"": 0, " 3 ": 3, "x": -1, "-2": -2} {
		if got := formExtra(in); got != want {
			t.Errorf("formExtra(%q) = %d, want %d", in, got, want)
		}
	}
}
