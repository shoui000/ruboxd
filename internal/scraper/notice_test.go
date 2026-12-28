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
				LastDay:   "2026-12-30",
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
		item("Almoço (Goiabeiras e Maruipe) - 211226", "") +
		item("Jantar suspenso de 22/12/26 a 30/12/26", "<p>Voltamos em janeiro.</p>") +
		item("Jantar suspenso em todos os RUs, exceto Maruípe", "<p>Voltamos em janeiro.</p>") +
		item("Jantar suspenso de 22 a 30/12/26", "") +
		item("Desjejum: novo horário a partir de 04/01/27", "<p>Abre às 7h.</p>") +
		item("Recesso", "") +
		item("Recesso", "<p>Voltamos em janeiro.</p>") +
		item("Jantar (Goiabeiras e Maruípe)", "<p>Não haverá jantar.</p>") +
		item("Funcionamento do RU em 30/11/26", "<p><strong>Bebida</strong></p><p>Traga seu copo</p>") +
		item("Almoço: novo valor", "<p><strong>Bebida</strong></p><p>Traga seu copo</p>") +
		item("Almoço (Goiabeiras e Maruipe) 21-12-26", "") +
		item("Almoço (Goiabeiras e Maruipe) - 21/12/26 - Retificado", "") +
		item("Almoço especial de Natal (Goiabeiras e Maruipe) - 17/12/26", "") +
		item("Jantar não será servido em 22/12/26", "") +
		item("Almoço especial da Semana do Servidor (Goiabeiras e Maruipe) - 17/12/26", "") +
		item("Almoço atrasado para 12h em 18/12/26", "") +
		item("Desjejum começa às 7h em 04/01/27", "") +
		item("Cardápio do Natal", "<p><strong>Salada</strong></p><p>Alface</p><p><strong>Suco</strong></p><p>Caju</p>") +
		item("Cardápio (Goiabeiras) - 21/12/26", "") +
		item("Jantar apenas para bolsistas em 22/12/26", "") +
		item("Cardápio: nova empresa assume em 04/01/27", "") +
		item("Mudanças nas refeições a partir de 04/01/27", "<p><strong>Salada</strong></p><p>Self-service</p><p><strong>Suco</strong></p><p>Traga seu copo</p>") +
		item("Almoço de Natal", "") +
		item("Almoço (Goiabeiras e Maruipe) - 21/12/26 (Retificação)", "") +
		item("Recesso (Goiabeiras) - 22/12/26", "") +
		item("Jantar especial suspenso", "") +
		item("Almoço (Goiabeiras/Maruípe) - 21/12/26 - Alterado", "") +
		item("Jantar de Natal (Goiabeiras) - 21/12/26", "") +
		item("Recesso (Goiabeiras e Maruípe)", "") +
		item("Desjejum (novo horário)", "<p>Abre às 7h.</p>") +
		item("Mudanças no atendimento", "<p><strong>Bebida</strong></p><p>Traga seu copo</p>") +
		item("Almoço - Goiabeiras e Maruípe - 21/12/26", "") +
		item("Amoço (Goiabeiras e Maruipe) - 21/12/26", "") +
		item("Jantar (Goiabeiras) - 23/12/26", "<p>Não haverá jantar.</p>") +
		item("Amoço (Goiabeiras) - 21/12/26", "<p><strong>Suco</strong></p><p>Caju</p>") +
		item("Jantar (Maruípe) suspenso", "") + "</channel></rss>"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range feed.Notices {
		got = append(got, n.Title)
	}
	want := []string{"Jantar suspenso durante o recesso", "Jantar suspenso de 22/12/26 a 30/12/26", "Jantar suspenso em todos os RUs, exceto Maruípe",
		"Jantar suspenso de 22 a 30/12/26", "Desjejum: novo horário a partir de 04/01/27", "Recesso", "Recesso",
		"Jantar (Goiabeiras e Maruípe)", "Funcionamento do RU em 30/11/26", "Almoço: novo valor", "Jantar não será servido em 22/12/26", "Almoço atrasado para 12h em 18/12/26", "Desjejum começa às 7h em 04/01/27",
		"Jantar apenas para bolsistas em 22/12/26", "Cardápio: nova empresa assume em 04/01/27", "Mudanças nas refeições a partir de 04/01/27", "Almoço de Natal",
		"Recesso (Goiabeiras) - 22/12/26", "Jantar especial suspenso", "Recesso (Goiabeiras e Maruípe)", "Desjejum (novo horário)", "Mudanças no atendimento"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("notices (-want +got):\n%s", diff)
	}
	var dates []string
	for _, m := range feed.Menus {
		dates = append(dates, m.Date)
	}
	if diff := cmp.Diff([]string{"2026-12-22", "2027-01-04", "2026-12-23"}, dates); diff != "" {
		t.Errorf("meals with a note (-want +got):\n%s", diff)
	}
}

// One item that cannot be parsed is reported and does not block the others.
func TestParseRSSBadItem(t *testing.T) {
	deep := strings.Repeat("<div>", 600)
	xml := strings.ReplaceAll(rssItem("Recesso", deep)+rssItem("Almoço (Goiabeiras) - 21/12/26", deep), "<description>",
		"<link>https://ru.ufes.br/conteudo/x</link><pubDate>Mon, 21 Dec 2026 14:42:03 +0000</pubDate><description>") +
		rssItem("Jantar - 21/12/26", "<p><strong>Suco</strong></p><p>Caju</p>")
	feed, err := ParseRSS(strings.NewReader("<rss><channel>" + xml + "</channel></rss>"))
	if err == nil || !strings.Contains(err.Error(), "Almoço (Goiabeiras)") {
		t.Errorf("err = %v, want the lunch reported", err)
	}
	if len(feed.Menus) != 1 || feed.Menus[0].Kind != Jantar {
		t.Errorf("menus = %+v, want the dinner", feed.Menus)
	}
	if len(feed.Notices) != 1 || feed.Notices[0].Title != "Recesso" {
		t.Errorf("notices = %+v, want the recess", feed.Notices)
	}
}

func TestParseRSSOldestIgnoresPinned(t *testing.T) {
	const item = "<item><title>x</title><pubDate>%s</pubDate></item>"
	var xml string
	for _, d := range []string{"Mon, 02 Mar 2026 12:00:00 +0000", "Mon, 21 Dec 2026 12:00:00 +0000", "Wed, 16 Dec 2026 12:00:00 +0000"} {
		xml += strings.Replace(item, "%s", d, 1)
	}
	feed, err := ParseRSS(strings.NewReader("<rss><channel>" + xml + "</channel></rss>"))
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC); !feed.Oldest.Equal(want) {
		t.Errorf("oldest = %v, want %v", feed.Oldest, want)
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
		{"other campus as the exception", "RUs fecham em 23/12/26, exceto Alegre", link, date, true, "2027-01-20"},
		{"exception in other words", "RUs fecham, com exceção do RU de Alegre", link, date, true, "2027-01-20"},
		{"exception with another preposition", "RUs fecham em 23/12, exceto no RU de Alegre", link, date, true, "2027-01-20"},
		{"exception of a unit", "RUs fecham, com exceção da unidade de Jerônimo Monteiro", link, date, true, "2027-01-20"},
		{"every unit", "Todas as unidades fecham em 23/12, inclusive Alegre", link, date, true, "2027-01-20"},
		{"every RU, counted", "Todos os 5 RUs fecham, de Alegre a São Mateus", link, date, true, "2027-01-20"},
		{"exception with a campus code", "RUs fecham em 23/12, exceto CEUNES (São Mateus)", link, date, true, "2027-01-20"},
		{"exception in parentheses", "RUs fecham em 23/12 (exceto: Alegre)", link, date, true, "2027-01-20"},
		{"every RU but one, in another clause", "RUs fecham em 23/12; Alegre funciona normalmente", link, date, true, "2027-01-20"},
		{"every RU, others named after", "Todos os RUs fecham em 23/12, inclusive os RUs de Alegre e São Mateus", link, date, true, "2027-01-20"},
		{"every RU, others open", "RUs fecham em 23/12; RUs de Alegre e São Mateus funcionam normalmente", link, date, true, "2027-01-20"},
		{"every RU, other in apposition", "Todos os RUs, Alegre inclusive, fecham", link, date, true, "2027-01-20"},
		{"other RUs after a colon", "RUs: Alegre e São Mateus fecham", link, date, false, ""},
		{"other RUs by region, with commas", "RUs do interior, Alegre e São Mateus, fecham", link, date, false, ""},
		{"other campus with another as the exception", "RU de Alegre fecha, exceto São Mateus", link, date, false, ""},
		{"Alegre right after the restaurant", "Restaurante Universitário Alegre fechado", link, date, false, ""},
		{"alegre as a plain word after e", "Um Natal feliz e alegre no RU", link, date, true, "2027-01-20"},
		{"other RUs after a verb", "RUs fecham em Alegre e São Mateus", link, date, false, ""},
		{"other RUs in recess", "RUs em recesso: Alegre e São Mateus", link, date, false, ""},
		{"other restaurants", "Funcionamento de restaurantes no recesso em Maruípe", link, date, false, ""},
		{"every RU, with a verb before the other", "Todos os RUs fecham em 23/12 inclusive Alegre", link, date, true, "2027-01-20"},
		{"other campus by its acronym", "RU do CEUNES fechado", link, date, false, ""},
		{"every RU, another in a clause after a dash", "RUs fecham em 23/12 - Alegre não abre em 24/12", link, date, true, "2027-01-20"},
		{"other campus after Ufes", "RU Ufes Alegre fechado", link, date, false, ""},
		{"units of something else", "RU de Maruípe distribui 200 unidades de copos", link, date, false, ""},
		{"other restaurants, not RUs", "RU de Maruípe fecha; procure outros restaurantes", link, date, false, ""},
		{"alegre as a plain word", "Um Natal mais alegre no RU", link, date, true, "2027-01-20"},
		{"other RUs by region", "RUs do sul (Alegre e Jerônimo Monteiro) fecham", link, date, false, ""},
		{"other RUs, plural", "RUs de Alegre e São Mateus fecham, incluindo Jerônimo Monteiro", link, date, false, ""},
		{"other RU, inclusive", "RU de São Mateus fecha, inclusive Alegre", link, date, false, ""},
		{"every restaurant of another campus", "Todos os Restaurantes Universitários de Alegre fecham", link, date, false, ""},
		{"other campus with an exception", "RU de Alegre fecha em janeiro, exceto aos sábados", link, date, false, ""},
		{"other campus with fewer seats", "RU de Maruípe com menos lugares", link, date, false, ""},
		{"every RU", "Todos os RUs, de Goiabeiras a Alegre, fecham", link, date, true, "2027-01-20"},
		{"a date in the title does not shorten it", "RU fechado de 22/12/26 a 3 de janeiro", link, date, true, "2027-01-20"},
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
