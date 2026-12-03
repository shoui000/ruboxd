package web

import (
	"html"
	"strings"
	"testing"

	"github.com/shoui000/ruboxd/internal/scraper"
)

func TestCompanionLine(t *testing.T) {
	for _, tc := range []struct {
		kind  scraper.Kind
		names []string
		extra int
		want  string
	}{
		{scraper.Almoco, nil, 0, ""},
		{scraper.Almoco, []string{"ana.l"}, 0, "almoçou com @ana.l"},
		{scraper.Jantar, []string{"ana.l", "bia_m"}, 0, "jantou com @ana.l e @bia_m"},
		{scraper.Desjejum, []string{"ana.l", "bia_m", "leo_ec"}, 0, "tomou café com @ana.l, @bia_m e @leo_ec"},
		{scraper.Almoco, []string{"ana.l"}, 1, "almoçou com @ana.l e mais 1 pessoa"},
		{scraper.Almoco, []string{"ana.l", "bia_m"}, 2, "almoçou com @ana.l, @bia_m e mais 2 pessoas"},
		{scraper.Almoco, nil, 1, "almoçou com 1 pessoa sem conta"},
		{scraper.Almoco, nil, 3, "almoçou com 3 pessoas sem conta"},
	} {
		if got := companionLine(tc.kind, tc.names, tc.extra); got != tc.want {
			t.Errorf("companionLine(%s, %q, %d) = %q, want %q", tc.kind, tc.names, tc.extra, got, tc.want)
		}
	}
}

func TestTodayShowsCompanions(t *testing.T) {
	f, _, leo := moderationSetup(t) // leo_ec's lunch review is id 2
	ana, err := f.users.ByUsername(t.Context(), "ana.l")
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO review_companions (review_id, user_id) VALUES (2, ?)`, ana.ID)
	f.exec(`UPDATE reviews SET extra_companions = 2 WHERE id = 2`)
	body := html.UnescapeString(f.get(t, leo, "/?refeicao=almoco").Body.String())
	if !strings.Contains(body, `<p class="review-with muted small">almoçou com @ana.l e mais 2 pessoas</p>`) {
		t.Error("the Today page lacks leo_ec's companion line")
	}
	// Ana's own review has no companions: one line only.
	if n := strings.Count(body, `class="review-with`); n != 1 {
		t.Errorf("%d companion lines, want 1", n)
	}
}
