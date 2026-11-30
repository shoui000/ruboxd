package scraper

import (
	"os"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/google/go-cmp/cmp"
)

func loadPage(t *testing.T, name string) *goquery.Document {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	doc, err := goquery.NewDocumentFromReader(f)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func item(component, raw string) Item { return Item{Component: component, Dish: ParseDish(raw)} }

func TestParseDayPage(t *testing.T) {
	const arroz = "Arroz Branco, Arroz Integral e Feijão"
	tests := []struct {
		file string
		want []Menu
	}{
		{
			// Breakfast cancelled (strike) and a dessert that differs per campus.
			file: "cardapio-2026-11-30.html",
			want: []Menu{
				{Date: "2026-11-30", Kind: Desjejum, Notice: "Não será servido desjejum em Goiabeiras e Maruípe no dia de hoje (30/11/2026, segunda feira), devido à paralisação dos rodoviários."},
				{Date: "2026-11-30", Kind: Almoco, Items: []Item{
					item("salada", "Alface"),
					item("salada", "Chuchu Cozido"),
					item("prato_principal", "Sassami Acebolado (não contém glúten / não contém lactose)"),
					item("opcao", "Torta de Canjiquinha (não contém glúten / contém lactose)****"),
					item("acompanhamento", arroz),
					item("guarnicao", "Farofa Crocante (não contém glúten / não contém lactose)***"),
					item("sobremesa", "Laranja"),
					item("suco", "Acerola"),
				}},
				{Date: "2026-11-30", Kind: Jantar, Items: []Item{
					item("salada", "Pepino"),
					item("salada", "Repolho Roxo"),
					item("prato_principal", "Almôndegas ao Sugo (contém glúten / não contém lactose)"),
					item("opcao", "Proteína de Soja com Milho e Ervilha (contém glúten / não contém lactose)***"),
					item("acompanhamento", arroz),
					item("guarnicao", "Legumes ao Molho Branco (contém glúten / contém lactose)"),
					item("sobremesa", "Melancia ou Doce de Goiabada"),
					item("suco", "Manga"),
				}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			got, err := ParseDayPage(loadPage(t, tt.file))
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("menus mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParseDayPageBreakfast(t *testing.T) {
	menus, err := ParseDayPage(loadPage(t, "cardapio-2026-11-27.html"))
	if err != nil {
		t.Fatal(err)
	}
	if len(menus) != 3 {
		t.Fatalf("got %d meals, want 3", len(menus))
	}
	want := Menu{Date: "2026-11-27", Kind: Desjejum, Items: []Item{
		item("pao", "Pão Doce (contém glúten)"),
		item("complemento", "Margarina com Sal"),
		item("bebida", "Café"),
		item("bebida", "Café com Leite Integral (contém lactose)"),
		item("suco", "Morango"),
		item("fruta", "Banana Prata"),
	}}
	if diff := cmp.Diff(want, menus[0]); diff != "" {
		t.Errorf("breakfast mismatch (-want +got):\n%s", diff)
	}
	for _, m := range menus {
		if len(m.Unknown) > 0 || m.Notice != "" || len(m.Items) == 0 {
			t.Errorf("%s: unknown=%v notice=%q items=%d", m.Kind, m.Unknown, m.Notice, len(m.Items))
		}
	}
}

func body(t *testing.T, html string) *goquery.Selection {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader("<div>" + html + "</div>"))
	if err != nil {
		t.Fatal(err)
	}
	return doc.Selection
}

func TestParseBody(t *testing.T) {
	tests := []struct {
		name        string
		html        string
		wantItems   []Item
		wantNotice  string
		wantUnknown []string
	}{
		{
			name:      "section titles with NBSP and trailing spaces",
			html:      "<p><strong>Prato Principal </strong></p><p>Lagarto</p><p><strong>Opção </strong></p><p>Grãos</p>",
			wantItems: []Item{item("prato_principal", "Lagarto"), item("opcao", "Grãos")},
		},
		{
			name:        "unknown section becomes outro and keeps its title",
			html:        "<p><strong>Ceia de Natal</strong></p><p>Rabanada</p>",
			wantItems:   []Item{{Component: "outro", SectionTitle: "Ceia de Natal", Dish: ParseDish("Rabanada")}},
			wantUnknown: []string{"Ceia de Natal"},
		},
		{
			name:      "only the Goiabeiras line of a per-campus dish",
			html:      "<p><strong>Sobremesa</strong></p><p>Goiabeiras: Melancia</p><p>Maruípe: Pé de Moleque</p><p>MARUIPE : Paçoca</p>",
			wantItems: []Item{item("sobremesa", "Melancia")},
		},
		{
			name:      "footnotes after a section are ignored",
			html:      "<p><strong>Suco</strong></p><p>Caju</p><p> </p><p>* Cardápio sujeito a alterações.</p><p>*** Preparação vegana.</p>",
			wantItems: []Item{item("suco", "Caju")},
		},
		{
			name:       "text before any section is a notice",
			html:       "<p>* Não haverá jantar hoje.</p><p>Pedimos desculpas.</p>",
			wantNotice: "Não haverá jantar hoje.\nPedimos desculpas.",
		},
		{
			name: "empty body",
			html: "<p> </p>",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, notice, unknown := ParseBody(body(t, tt.html))
			if diff := cmp.Diff(tt.wantItems, items); diff != "" {
				t.Errorf("items (-want +got):\n%s", diff)
			}
			if notice != tt.wantNotice {
				t.Errorf("notice = %q, want %q", notice, tt.wantNotice)
			}
			if diff := cmp.Diff(tt.wantUnknown, unknown); diff != "" {
				t.Errorf("unknown (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParseTitle(t *testing.T) {
	tests := []struct {
		title    string
		wantKind Kind
		wantDate string
		wantErr  bool
	}{
		{"Almoço (Goiabeiras e Maruipe) - 05/12/26", Almoco, "2026-12-05", false},
		{"Jantar (Goiabeiras e Maruipe) - 04/12/26 ", Jantar, "2026-12-04", false},
		{"Desjejum (Goiabeiras e Maruipe ) - 27/11/26 - sexta-feira", Desjejum, "2026-11-27", false},
		{"ALMOCO - 01/02/27", Almoco, "2027-02-01", false},
		{"Funcionamento do desjejum dos RUs de Goiabeiras e Maruípe em 30/11/26", "", "", true},
		{"Almoço (Goiabeiras e Maruipe)", "", "", true},
		{"Jantar - 31/02/26", "", "", true},
		{"", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			kind, date, err := ParseTitle(tt.title)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if kind != tt.wantKind || date != tt.wantDate {
				t.Errorf("got (%q, %q), want (%q, %q)", kind, date, tt.wantKind, tt.wantDate)
			}
		})
	}
}

func TestHash(t *testing.T) {
	base := []Item{item("prato_principal", "Frango Grelhado"), item("opcao", "Grão-de-bico***")}
	same := func(name string, other []Item) {
		t.Run("same: "+name, func(t *testing.T) {
			if Hash(base) != Hash(other) {
				t.Error("hash changed, want equal")
			}
		})
	}
	differ := func(name string, other []Item) {
		t.Run("differs: "+name, func(t *testing.T) {
			if Hash(base) == Hash(other) {
				t.Error("hash equal, want different")
			}
		})
	}
	same("case, accents and spacing", []Item{item("prato_principal", "frango  grelhado"), item("opcao", "Grao-de-bico ***")})
	differ("dish swapped", []Item{item("prato_principal", "Peixe Empanado"), item("opcao", "Grão-de-bico***")})
	differ("order changed", []Item{base[1], base[0]})
	differ("tag changed", []Item{item("prato_principal", "Frango Grelhado"), item("opcao", "Grão-de-bico****")})
	differ("component changed", []Item{item("guarnicao", "Frango Grelhado"), item("opcao", "Grão-de-bico***")})
	differ("dish removed", base[:1])
	differ("empty menu", nil)
	// Field separators keep adjacent fields from merging into the same text.
	if Hash([]Item{item("salada", "a b")}) == Hash([]Item{item("salada", "a"), item("salada", "b")}) {
		t.Error("one dish and two dishes hash the same")
	}
}
