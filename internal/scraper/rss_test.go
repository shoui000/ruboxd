package scraper

import (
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
	menus, err := ParseRSS(f)
	if err != nil {
		t.Fatal(err)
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
