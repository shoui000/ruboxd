package scraper

import (
	"bytes"
	"html"
	"os"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestParseRSS(t *testing.T) {
	f, err := os.Open("testdata/rss-2026-11-30.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	feed, err := ParseRSS(f)
	if err != nil {
		t.Fatal(err)
	}
	menus, skipped := feed.Menus, feed.Skipped
	if len(skipped) != 1 || !strings.HasPrefix(skipped[0], "Funcionamento do desjejum") {
		t.Errorf("skipped = %q, want the breakfast notice", skipped)
	}

	var got []string
	for _, m := range menus {
		got = append(got, m.Date+" "+string(m.Kind))
		if len(m.Items) == 0 || m.Notice != "" || len(m.Unknown) > 0 {
			t.Errorf("%s %s: items=%d notice=%q unknown=%v", m.Date, m.Kind, len(m.Items), m.Notice, m.Unknown)
		}
	}
	// The breakfast notice ("Funcionamento do desjejum…") is not a menu.
	want := []string{
		"2026-12-04 jantar", "2026-12-03 jantar", "2026-12-02 jantar", "2026-12-01 jantar", "2026-11-30 jantar",
		"2026-12-05 almoco", "2026-12-04 almoco", "2026-12-03 almoco", "2026-12-02 almoco",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("menus (-want +got):\n%s", diff)
	}

	wantLunch := []Item{
		item("salada", "Mix de Folhas"),
		item("salada", "Pepino"),
		item("prato_principal", "Lagarto ao Molho Madeira (contém glúten / não contém lactose)"),
		item("opcao", "Grãos com Couve Flor e Brócolis (contém glúten / não contém lactose)***"),
		item("acompanhamento", "Arroz Branco, Arroz Integral e Feijão"),
		item("guarnicao", "Purê de Batata Doce (não contém glúten / não contém lactose)***"),
		item("sobremesa", "Maça ou Doce de Leite"),
		item("suco", "Goiaba"),
	}
	if diff := cmp.Diff(wantLunch, menus[5].Items); diff != "" {
		t.Errorf("lunch 2026-12-05 (-want +got):\n%s", diff)
	}
}

func TestParseRSSInvalid(t *testing.T) {
	if _, err := ParseRSS(strings.NewReader("<rss><channel><item>")); err == nil {
		t.Error("expected an error for truncated XML")
	}
}

func rssItem(title, body string) string {
	return "<item><title>" + title + "</title><description>" +
		html.EscapeString(`<div class="field-name-body">`+body+`</div>`) + "</description></item>"
}

func TestParseRSSItems(t *testing.T) {
	const caju = "<p><strong>Suco</strong></p><p>Caju</p>"
	tests := []struct {
		name        string
		xml         []byte
		want        []string // "date kind"
		wantSkipped []string
		wantErr     bool
	}{
		{
			name: "HTML entities in the title",
			xml:  []byte("<rss><channel>" + rssItem("Almo&ccedil;o - 30/11/26", caju) + "</channel></rss>"),
			want: []string{"2026-11-30 almoco"},
		},
		{
			name: "feed in ISO-8859-1",
			xml: append(append([]byte(`<?xml version="1.0" encoding="ISO-8859-1"?><rss><channel><item><title>Almo`), 0xe7),
				[]byte(`o - 30/11/26</title><description>`+html.EscapeString(`<div class="field-name-body">`+caju+`</div>`)+`</description></item></channel></rss>`)...),
			want: []string{"2026-11-30 almoco"},
		},
		{
			name:        "Maruípe-only menu and announcements are skipped",
			xml:         []byte("<rss><channel>" + rssItem("Almoço (Maruípe) - 03/12/26", caju) + rssItem("Funcionamento do RU", "") + "</channel></rss>"),
			wantSkipped: []string{"Almoço (Maruípe) - 03/12/26", "Funcionamento do RU"},
		},
		{
			name:        "meal without a date is skipped, the others are kept",
			xml:         []byte("<rss><channel>" + rssItem("Jantar (Goiabeiras)", caju) + rssItem("Almoço - 01/12/26", caju) + "</channel></rss>"),
			want:        []string{"2026-12-01 almoco"},
			wantSkipped: []string{"Jantar (Goiabeiras)"},
		},
		{
			name: "item without dishes or notice is skipped",
			xml: []byte("<rss><channel><item><title>Almoço - 02/12/26</title><description>Resumo do cardápio</description></item>" +
				rssItem("Jantar - 02/12/26", "") + "</channel></rss>"),
			wantSkipped: []string{"Almoço - 02/12/26", "Jantar - 02/12/26"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			feed, err := ParseRSS(bytes.NewReader(tt.xml))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			var got []string
			for _, m := range feed.Menus {
				got = append(got, m.Date+" "+string(m.Kind))
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("menus (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantSkipped, feed.Skipped); diff != "" {
				t.Errorf("skipped (-want +got):\n%s", diff)
			}
		})
	}
}
