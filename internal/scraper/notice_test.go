package scraper

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestParseRSSNotices(t *testing.T) {
	tests := []struct {
		file   string
		want   []Notice
		oldest time.Time
	}{
		{
			// The notice about Maruípe only is left out.
			file: "rss-2026-12-22.xml",
			want: []Notice{{
				Title:     "RU realiza semana de formação no fim de ano e adotam horário especial de recesso",
				URL:       "https://ru.ufes.br/conteudo/ru-realiza-semana-de-formacao-no-fim-de-ano-e-adotam-horario-especial-de-recesso",
				Published: time.Date(2026, 12, 21, 14, 42, 3, 0, time.UTC),
				LastDay:   "2027-01-20",
			}},
			oldest: time.Date(2026, 12, 16, 18, 19, 32, 0, time.UTC),
		},
		{
			file: "rss-2026-11-30.xml",
			want: []Notice{{
				Title:     "Funcionamento do desjejum dos RUs de Goiabeiras e Maruípe em 30/11/26",
				URL:       "https://ru.ufes.br/conteudo/funcionamento-do-desjejum-dos-rus-de-goiabeiras-e-maruipe-em-301126",
				Published: time.Date(2026, 11, 30, 9, 12, 23, 0, time.UTC),
				LastDay:   "2026-11-30",
			}},
			oldest: time.Date(2026, 11, 27, 18, 18, 7, 0, time.UTC),
		},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			f, err := os.Open("testdata/" + tt.file)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			feed, err := ParseRSS(f)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.want, feed.Notices); diff != "" {
				t.Errorf("notices (-want +got):\n%s", diff)
			}
			if !feed.Oldest.Equal(tt.oldest) {
				t.Errorf("oldest = %v, want %v", feed.Oldest, tt.oldest)
			}
		})
	}
}

// A title that starts with a meal is a notice when it has no date and the
// body has no dishes.
func TestParseRSSMealNotice(t *testing.T) {
	item := func(title, body string) string {
		return strings.Replace(rssItem(title, body), "<description>",
			"<link>https://ru.ufes.br/conteudo/x</link><pubDate>Mon, 21 Dec 2026 14:42:03 +0000</pubDate><description>", 1)
	}
	feed, err := ParseRSS(strings.NewReader("<rss><channel>" +
		item("Jantar suspenso durante o recesso", "<p>Voltamos em janeiro.</p>") +
		item("Jantar (Goiabeiras)", "<p><strong>Suco</strong></p><p>Caju</p>") +
		item("Jantar (Maruípe) suspenso", "") + "</channel></rss>"))
	if err != nil {
		t.Fatal(err)
	}
	if len(feed.Notices) != 1 || feed.Notices[0].Title != "Jantar suspenso durante o recesso" || len(feed.Skipped) != 3 {
		t.Errorf("notices = %+v, skipped = %q; want only the suspended dinner as a notice", feed.Notices, feed.Skipped)
	}
}

func TestNewNotice(t *testing.T) {
	const (
		link = "https://ru.ufes.br/conteudo/aviso"
		date = "Mon, 21 Dec 2026 14:42:03 +0000"
	)
	tests := []struct {
		name, title, link, date string
		wantOK                  bool
		wantLast                string
	}{
		{"no campus", "Recesso de fim de ano", link, date, true, "2027-01-20"},
		{"Goiabeiras and Maruípe", "Horário em Goiabeiras e Maruípe", link, date, true, "2027-01-20"},
		{"Maruípe only", "RU DE MARUÍPE - AJUSTE NO HORÁRIO", link, date, false, ""},
		{"Maruípe without the accent", "RU de Maruipe fechado", link, date, false, ""},
		{"other campus", "RU de São Mateus fechado", link, date, false, ""},
		{"about one day", "RU fechado em 23/12/2026", link, date, true, "2026-12-23"},
		{"about a period", "Recesso de 22/12/26 a 30/12/26", link, date, true, "2026-12-30"},
		{"about a day far away", "Reforma em 01/06/2027", link, date, true, "2027-01-20"},
		{"date before it was published", "Esclarecimento sobre 18/12/26", link, date, true, "2027-01-20"},
		{"date is a start", "Novo horário a partir de 04/01/27", link, date, true, "2027-01-20"},
		{"start with an end", "Recesso a partir de 22/12/26 até 30/12/26", link, date, true, "2026-12-30"},
		{"start time on one day", "RU fechado em 23/12/26 a partir das 14h", link, date, true, "2026-12-23"},
		{"start verb", "Horário de férias inicia em 04/01/27", link, date, true, "2027-01-20"},
		{"reopening", "RU reabre em 04/01/27", link, date, true, "2027-01-20"},
		{"new hours", "Novo horário do desjejum em 04/01/27", link, date, true, "2027-01-20"},
		{"period with a hyphen", "Recesso 22/12/26-30/12/26", link, date, true, "2026-12-30"},
		{"day without a year", "RU fechado nesta quarta (23/12)", link, date, true, "2026-12-23"},
		{"period into the next year", "Recesso de 22/12/26 a 08/01", link, date, true, "2027-01-08"},
		{"period in one month", "Recesso de 22 a 30/12", link, date, true, "2026-12-30"},
		{"invalid date", "RU fechado em 31/02/27", link, date, true, "2027-01-20"},
		{"published late at night in Brasília", "Recesso", link, "Tue, 22 Dec 2026 01:00:00 +0000", true, "2027-01-20"},
		{"no publication date", "Recesso", link, "", false, ""},
		{"no title", "", link, date, false, ""},
		{"link to another site", "Recesso", "https://example.org/x", date, false, ""},
		{"script link", "Recesso", "javascript:alert(1)", date, false, ""},
		{"http link becomes https", "Recesso", "http://ru.ufes.br/conteudo/aviso", date, true, "2027-01-20"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, ok := newNotice(tt.title, tt.link, tt.date)
			if ok != tt.wantOK || n.LastDay != tt.wantLast {
				t.Fatalf("newNotice = %+v, %v; want ok %v until %q", n, ok, tt.wantOK, tt.wantLast)
			}
			if ok && n.URL != link {
				t.Errorf("URL = %q, want %q", n.URL, link)
			}
		})
	}
	if n, _ := newNotice(strings.Repeat("ç", 300), link, date); len([]rune(n.Title)) != maxNoticeTitle {
		t.Errorf("a long title has %d characters, want %d", len([]rune(n.Title)), maxNoticeTitle)
	}
}
