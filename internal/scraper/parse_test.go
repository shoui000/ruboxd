package scraper

import (
	"errors"
	"fmt"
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

func dish(raw string) Dish {
	d, ok := ParseDish(raw)
	if !ok {
		panic("test dish with empty name: " + raw)
	}
	return d
}

func item(component, raw string) Item { return Item{Component: component, Dish: dish(raw)} }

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
		{
			// Lunch uses the plural "Saladas", dinner the singular "Salada" (#153).
			file: "cardapio-2026-12-16.html",
			want: []Menu{
				{Date: "2026-12-16", Kind: Desjejum, Items: []Item{
					item("pao", "Pão Doce (contém glúten)"),
					item("complemento", "Margarina com Sal"),
					item("bebida", "Café"),
					item("bebida", "Café com Leite Integral (contém lactose)"),
					item("suco", "Goiaba"),
					item("fruta", "Abacaxi"),
				}},
				{Date: "2026-12-16", Kind: Almoco, Items: []Item{
					item("salada", "Chicória"),
					item("salada", "Chuchu Cozido"),
					item("prato_principal", "Almôndega ao Molho (contém glúten / não contém lactose)"),
					item("opcao", "Almôndega de Soja (contém glúten / não contém lactose)***"),
					item("acompanhamento", arroz),
					item("guarnicao", "Virado de Couve (não contém glúten / não contém lactose)***"),
					item("sobremesa", "Laranja"),
					item("suco", "Abacaxi"),
				}},
				{Date: "2026-12-16", Kind: Jantar, Items: []Item{
					item("salada", "Feijão Branco"),
					item("salada", "Pepino"),
					item("prato_principal", "Fricassê de Frango (contém glúten / contém lactose)"),
					item("opcao", "Hambúrguer de Soja (contém glúten / não contém lactose)***"),
					item("acompanhamento", arroz),
					item("guarnicao", "Patata Palha (não contém glúten / não contém lactose)***"),
					item("sobremesa", "Maça ou Pé de Moleque"),
					item("suco", "Caju"),
				}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			got, skipped, err := ParseDayPage(loadPage(t, tt.file))
			if err != nil {
				t.Fatal(err)
			}
			if len(skipped) != 0 {
				t.Errorf("skipped = %q, want none", skipped)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("menus mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParseDayPageBreakfast(t *testing.T) {
	menus, _, err := ParseDayPage(loadPage(t, "cardapio-2026-11-27.html"))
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

// The site forgot the bold of "Complemento" (#193).
func TestParseDayPagePlainTitle(t *testing.T) {
	menus, _, err := ParseDayPage(loadPage(t, "cardapio-2026-12-17.html"))
	if err != nil {
		t.Fatal(err)
	}
	want := Menu{Date: "2026-12-17", Kind: Desjejum, Items: []Item{
		item("pao", "Pão Francês (contém glúten)"),
		item("complemento", "Margarina com Sal"),
		item("bebida", "Café"),
		item("bebida", "Café com Leite Integral (contém lactose)"),
		item("suco", "Acerola"),
		item("fruta", "Melancia"),
	}}
	if len(menus) == 0 {
		t.Fatal("no meals")
	}
	if diff := cmp.Diff(want, menus[0]); diff != "" {
		t.Errorf("breakfast mismatch (-want +got):\n%s", diff)
	}
}

// The legend at the end of each meal says what its asterisks mean, and it
// changes from meal to meal (#191).
func TestParseDayPageLegend(t *testing.T) {
	tests := []struct {
		file string
		kind Kind
		want map[string]string // dish name to its diet tag
	}{
		{"cardapio-2026-12-09.html", Almoco, map[string]string{
			"Escondidinho de Batata Doce com Proteína de Soja": "vegano",
			"Canjiquinha com Calabresa":                        "tem opção vegana", // "**** Será ofertada uma cuba de preparação vegana."
		}},
		{"cardapio-2026-12-11.html", Almoco, map[string]string{
			"Quibe Vegetariano":                 "vegetariano",
			"Macarrão Espaguete ao Alho e Óleo": "vegano",
		}},
		{"cardapio-2026-12-11.html", Jantar, map[string]string{ // swapped: "***" is vegetarian and "****" vegan
			"Torta de Canjiquinha": "vegetariano",
			"Creme de Ervilha":     "vegano",
		}},
		{"cardapio-2026-12-18.html", Almoco, map[string]string{ // "***" is vegetarian
			"Torta de Proteína de Soja com Queijo": "vegetariano",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.file+" "+string(tt.kind), func(t *testing.T) {
			menus, _, err := ParseDayPage(loadPage(t, tt.file))
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for _, m := range menus {
				if m.Kind != tt.kind {
					continue
				}
				for _, it := range m.Items {
					for _, tag := range it.Dish.Tags {
						if isDietTag(tag) {
							got[it.Dish.Name] += tag
						}
					}
				}
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("diet tags (-want +got):\n%s", diff)
			}
		})
	}
}

// A dish that differs per campus, with the campus after it (#192).
func TestParseDayPageCampusAfterDish(t *testing.T) {
	tests := []struct {
		file      string
		kind      Kind
		component string
		want      string
	}{
		{"cardapio-2026-11-24.html", Desjejum, "suco", "Caju"},
		{"cardapio-2026-11-24.html", Almoco, "suco", "Acerola"},
		{"cardapio-2026-12-02.html", Jantar, "sobremesa", "Melancia ou Paçoca"},
	}
	for _, tt := range tests {
		t.Run(tt.file+" "+string(tt.kind), func(t *testing.T) {
			menus, _, err := ParseDayPage(loadPage(t, tt.file))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, m := range menus {
				for _, it := range m.Items {
					if m.Kind == tt.kind && it.Component == tt.component {
						got = append(got, it.Dish.Name)
					}
				}
			}
			if diff := cmp.Diff([]string{tt.want}, got); diff != "" {
				t.Errorf("%s (-want +got):\n%s", tt.component, diff)
			}
		})
	}
}

func TestGoiabeirasDishes(t *testing.T) {
	tests := []struct {
		line string
		want []string
	}{
		{"Caju", []string{"Caju"}},
		{"Suco (Caju)", []string{"Suco (Caju)"}},
		{"Goiabeiras: Caju", []string{"Caju"}},
		{"Maruípe: Caju", nil},
		{"Caju (Goiabeiras) / Abacaxi (Maruipe)", []string{"Caju"}},
		{"Abacaxi (MARUÍPE) / Caju (goiabeiras)", []string{"Caju"}},
		{"Caju (Goiabeiras) e Abacaxi (Maruípe).", []string{"Caju"}},
		{"Caju (Goiabeiras)", []string{"Caju"}},
		{"Abacaxi (Maruípe)", nil},
		{"Caju (Goiabeiras e Maruípe)", []string{"Caju"}},
		{"Caju (Goiabeiras) / Uva (Goiabeiras/Maruípe)", []string{"Caju", "Uva"}},
		{"Arroz c/ Brócolis (Goiabeiras) / Farofa (Maruípe)", []string{"Arroz c/ Brócolis"}},
		{"Torta (contém glúten / contém lactose) (Goiabeiras)*** / Bolo (Maruípe)", []string{"Torta (contém glúten / contém lactose)***"}},
		{"Torta (Goiabeiras) (contém glúten) / Bolo (Maruípe) (contém ovo)", []string{"Torta (contém glúten)"}},
		{"Melancia ou Paçoca em Goiabeiras e Cocada em Maruípe", []string{"Melancia ou Paçoca"}},
		{"Cocada em Maruípe e Melancia em Goiabeiras", []string{"Melancia"}},
		{"Melancia em Goiabeiras e Maruípe", []string{"Melancia"}},
		{"Caju (Goiabeiras) / Abacaxi (Marui\u0301pe)", []string{"Caju"}}, // decomposed accent
		// Not understood as a whole: the line stays as it is.
		{"Caju (Goiabeiras) / Abacaxi", []string{"Caju (Goiabeiras) / Abacaxi"}},
		{"Caju / Abacaxi (Maruípe)", []string{"Caju / Abacaxi (Maruípe)"}},
		{"Caju (Goiabeiras) ou Abacaxi (Maruípe)", []string{"Caju (Goiabeiras) ou Abacaxi (Maruípe)"}},
		{"Caju (Goiabeiras) / Maruípe: Abacaxi", []string{"Caju (Goiabeiras) / Maruípe: Abacaxi"}},
		{"Caju (Goiabeiras) e (Maruípe)", []string{"Caju (Goiabeiras) e (Maruípe)"}},
		{"Melancia em Goiabeiras/Maruípe", []string{"Melancia em Goiabeiras/Maruípe"}},
		{"Bolo de Milho (contém ovo) (Maruípe)", nil},
		{"Melancia. Cocada em Maruípe", []string{"Melancia. Cocada em Maruípe"}},
		{"Caju + Abacaxi (Maruípe)", []string{"Caju + Abacaxi (Maruípe)"}},
		{"Caju — Abacaxi (Maruípe)", []string{"Caju — Abacaxi (Maruípe)"}},
		{"Caju (contém glúten) Abacaxi (Maruípe)", []string{"Caju (contém glúten) Abacaxi (Maruípe)"}},
		{"Bolo de milho*** Pudim em Maruípe", []string{"Bolo de milho*** Pudim em Maruípe"}},
		{"Melancia substituída por Cocada em Maruípe", []string{"Melancia substituída por Cocada em Maruípe"}},
		{"Melancia e Cocada em Maruípe", []string{"Melancia e Cocada em Maruípe"}},
		{"Caju ou Abacaxi (Maruípe)", []string{"Caju ou Abacaxi (Maruípe)"}},
		{"Caju/Abacaxi (Maruípe)", []string{"Caju/Abacaxi (Maruípe)"}},
		{"Melancia não disponível em Maruípe", []string{"Melancia não disponível em Maruípe"}},
		{"Cocada (Maruípe) (Goiabeiras)", []string{"Cocada (Maruípe) (Goiabeiras)"}},
		{"Melancia (Goiabeiras) (Maruípe)", []string{"Melancia (Goiabeiras) (Maruípe)"}},
		{"Melancia só em Goiabeiras / Cocada só em Maruípe", []string{"Melancia só em Goiabeiras / Cocada só em Maruípe"}},
		{"Melancia, em Goiabeiras", []string{"Melancia, em Goiabeiras"}},
		{"Goiabeiras: Caju (Maruípe)", []string{"Caju (Maruípe)"}},
		{"Melancia, exceto em Maruípe", []string{"Melancia, exceto em Maruípe"}},
		{"Torta (Goiabeiras) - contém glúten", []string{"Torta (Goiabeiras) - contém glúten"}},
		{"Pera em calda", []string{"Pera em calda"}},
	}
	for _, tt := range tests {
		t.Run(tt.line, func(t *testing.T) {
			var got []string
			for _, d := range goiabeirasDishes(tt.line) {
				got = append(got, NormKey(d)+strings.Join(dish(d).Tags, ","))
			}
			var want []string
			for _, d := range tt.want {
				want = append(want, NormKey(d)+strings.Join(dish(d).Tags, ","))
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("dishes (-want +got):\n%s", diff)
			}
		})
	}
}

func isDietTag(tag string) bool {
	return strings.Contains(tag, "vegan") || strings.Contains(tag, "vegetarian")
}

func TestLegendMarks(t *testing.T) {
	tests := []struct {
		line string
		want string // "3 vegano, 4 vegetariano"
	}{
		{"*** Preparação vegana.", "3 vegano"},
		{"**** Preparação vegetariana.", "4 vegetariano"},
		{"****Preparação Vegetariana.", "4 vegetariano"},
		{"*** Preparação Vegetariana", "3 vegetariano"},
		{"*** Preparações veganas.", "3 vegano"},
		{"*** Prato vegano", "3 vegano"},
		{"*** Vegano", "3 vegano"},
		{"**** Será ofertado uma cuba de opção vegetariana.", "4 tem opção vegetariana"},
		{"**** Será ofertada opção vegetariana da preparação.", "4 tem opção vegetariana"},
		{"**** Será ofertada uma cuba de preparação vegana.", "4 tem opção vegana"},
		{"***** Preparação sera ofertada 1 cuba vegana", "5 tem opção vegana"},
		{"**** Preparação com opção vegetariana.", "4 tem opção vegetariana"},
		{"**** Preparação terá uma cuba vegana.", "4 tem opção vegana"},
		{"*** Opção vegana", "3 tem opção vegana"},
		{"*** Preparação vegana. **** Será ofertada opção vegetariana da preparação.", "3 vegano, 4 tem opção vegetariana"},
		{"* Cardápio sujeito a alterações. *** Preparação vegana.", "3 vegano"},
		// Vegan or vegetarian: only the weaker claim holds for sure.
		{"*** Preparação vegana ou vegetariana.", "3 vegetariano"},
		{"*** Preparação não vegana.", ""},
		{"*** Preparação com leite, não é vegana.", ""},
		{"**** Não será ofertada opção vegetariana da preparação.", ""},
		{"**** Preparação sem opção vegetariana.", ""},
		{"*** Preparação com molho vegano.", ""}, // not clearly about the dish
		{"* Cardápio sujeito a alterações.", ""},
		{"** Informamos que todas as nossas preparações podem conter traços de glúten e leite (contaminação cruzada).", ""},
		{"***Torta Vegana de Legumes", ""}, // a dish
		{"***Opção Vegana", ""},
		{"***Vegano", "3 vegano"},
		{"*** Preparação vegana, contém leite.", ""},
		{"*** Preparação vegana. Contém ovo.", ""},
		{"*** Preparação vegetariana, contém leite.", "3 vegetariano"},
		{"*** Preparação vegetariana, contém bacon.", ""},
		{"*** Preparação vegana, não contém leite.", "3 vegano"},
		{"**** Será retirada a opção vegetariana", ""},
		{"*** Preparação vegetariana, contém atum.", ""},
		{"*** Preparação vegana, contém requeijão.", ""},
		{"**** Opção vegetariana indisponível.", ""},
		{"**** Opção vegana esgotada.", ""},
		{"*** Preparação vegana, não contém glúten e contém leite.", ""},
		{"*** Preparação vegana sem lactose e com ovo.", ""},
		{"*** Preparação vegetariana, pode conter bacon.", ""},
		{"*** Preparação vegana, sem glúten e lactose.", "3 vegano"},
		{"*** Preparação vegana. Acompanha molho com queijo.", ""},
		{"**** Opção vegetariana. Esgotada.", ""},
		{"**** Terá opção vegetariana.", "4 tem opção vegetariana"},
		{"**** Haverá substituição da opção vegetariana por ovo", ""},
		{"*** Preparação vegana. Cardápio sujeito a alterações.", "3 vegano"},
		{"*** Preparação vegana. Não é vegetariana.", ""},
		{"*** Preparação vegana (sem ingredientes de origem animal).", "3 vegano"},
		{"*** Preparação vegana, sem leite e ovos.", "3 vegano"},
		{"**** Preparação vegana pode ser solicitada no balcão.", ""},
		{"**** Será ofertado molho vegano.", ""},
		{"*** Preparação com carne. Molho vegano disponível.", ""},
		{"**** Será ofertada preparação vegana.", "4 tem opção vegana"},
		{"****Será ofertada opção vegetariana da preparação.", "4 tem opção vegetariana"},
		{"*** Preparação vegana (contém glúten).", "3 vegano"},
		{"*** Preparação vegana, podendo conter traços de leite.", "3 vegano"},
		{"***Prato Vegetariano", ""},
		{"*** - Preparação vegana", "3 vegano"},
		{"*** Preparação vegana e **** vegetariana.", "3 vegano, 4 vegetariano"},
		{"*** Preparação vegana (sem lactose).", "3 vegano"},
		{"**** Preparação vegetariana com opção vegana.", ""},
		{"***Quibe de Abóbora (opção vegana)", ""},
		{"***Opção Vegana: Quibe de Abóbora", ""},
		{"Preparação vegana", ""},
	}
	for _, tt := range tests {
		t.Run(tt.line, func(t *testing.T) {
			var got []string
			for _, m := range legendMarks(tt.line) {
				got = append(got, fmt.Sprintf("%d %s", m.n, m.tag))
			}
			if g := strings.Join(got, ", "); g != tt.want {
				t.Errorf("legendMarks = %q, want %q", g, tt.want)
			}
		})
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
			name:        "unknown section becomes outro and keeps its title without the colon",
			html:        "<p><strong>Ceia de Natal:</strong></p><p>Rabanada</p><p><strong>Suco</strong></p><p>Uva</p>",
			wantItems:   []Item{{Component: "outro", SectionTitle: "Ceia de Natal", Dish: dish("Rabanada")}, item("suco", "Uva")},
			wantUnknown: []string{"Ceia de Natal"},
		},
		{
			name:      "a title without bold, after a blank paragraph",
			html:      "<p><strong>Salada</strong></p><p>Alface</p><p> </p><p>Guarnição:</p><p>Farofa</p><p><strong>Suco</strong></p><p>Caju</p>",
			wantItems: []Item{item("salada", "Alface"), item("guarnicao", "Farofa"), item("suco", "Caju")},
		},
		{
			name:      "a dish named like a breakfast section at lunch",
			html:      "<p><strong>Sobremesa</strong></p><p>Gelatina</p><p>Fruta</p><p>Doce de Leite</p>",
			wantItems: []Item{item("sobremesa", "Gelatina"), item("sobremesa", "Fruta"), item("sobremesa", "Doce de Leite")},
		},
		{
			name:      "a dish named like a section that has its own title",
			html:      "<p><strong>Sobremesa</strong></p><p>Gelatina</p><p>Suco</p><p>Pudim</p><p><strong>Suco</strong></p><p>Caju</p>",
			wantItems: []Item{item("sobremesa", "Gelatina"), item("sobremesa", "Suco"), item("sobremesa", "Pudim"), item("suco", "Caju")},
		},
		{
			name:      "a dish named like a section, alone or last in its own",
			html:      "<p><strong>Opção</strong></p><p>Salada</p><p><strong>Guarnição</strong></p><p>Farofa</p><p>Acompanhamento</p>",
			wantItems: []Item{item("opcao", "Salada"), item("guarnicao", "Farofa"), item("guarnicao", "Acompanhamento")},
		},
		{
			name:      "a dish named like a section, out of its usual place",
			html:      "<p><strong>Prato Principal</strong></p><p>Frango</p><p><strong>Opção</strong></p><p>Ovo</p><p>Salada</p><p>Quibe</p><p><strong>Suco</strong></p><p>Uva</p>",
			wantItems: []Item{item("prato_principal", "Frango"), item("opcao", "Ovo"), item("opcao", "Salada"), item("opcao", "Quibe"), item("suco", "Uva")},
		},
		{
			name:      "a title without bold before a blank paragraph",
			html:      "<p><strong>Pão</strong></p><p>Pão Francês</p><p>Complemento</p><p> </p><p>Margarina</p><p><strong>Bebida</strong></p><p>Café</p>",
			wantItems: []Item{item("pao", "Pão Francês"), item("complemento", "Margarina"), item("bebida", "Café")},
		},
		{
			name:      "a title without bold between lines for the other campus",
			html:      "<p><strong>Guarnição</strong></p><p>Farofa</p><p>Maruípe: Purê</p><p>Sobremesa</p><p>Maruípe: Cocada</p><p>Goiabeiras: Melancia</p>",
			wantItems: []Item{item("guarnicao", "Farofa"), item("sobremesa", "Melancia")},
		},
		{
			name:      "a title without bold after the note of a dish",
			html:      "<p><strong>Opção</strong></p><p>Tutu****</p><p>**** Será ofertada opção vegetariana da preparação.</p><p>Guarnição</p><p>***Farofa</p><p><strong>Suco</strong></p><p>Caju</p><p> </p><p>*** Preparação vegana.</p>",
			wantItems: []Item{item("opcao", "Tutu (tem opção vegetariana)"), item("guarnicao", "Farofa (vegano)"), item("suco", "Caju")},
		},
		{
			name:      "a title without bold before a bold legend",
			html:      "<p><strong>Guarnição</strong></p><p>Farofa</p><p>Sobremesa</p><p>Laranja</p><p> </p><p><strong>*** Preparação vegana.</strong></p>",
			wantItems: []Item{item("guarnicao", "Farofa"), item("sobremesa", "Laranja")},
		},
		{
			name:      "a title without bold, with a second menu after the legend",
			html:      "<p><strong>Salada</strong></p><p>Alface</p><p>Guarnição</p><p>Farofa</p><p> </p><p>*** Preparação vegana.</p><p><strong>Salada</strong></p><p>Couve</p><p><strong>Guarnição</strong></p><p>Purê</p>",
			wantItems: []Item{item("salada", "Alface"), item("guarnicao", "Farofa")},
		},
		{
			name:      "a dish named like a section, with tags",
			html:      "<p><strong>Bebida</strong></p><p>Café</p><p>Fruta (não contém lactose)</p><p>Leite</p>",
			wantItems: []Item{item("bebida", "Café"), item("bebida", "Fruta (não contém lactose)"), item("bebida", "Leite")},
		},
		{
			name:      "a title without bold before a dish named like a breakfast section",
			html:      "<p><strong>Guarnição</strong></p><p>Farofa</p><p>Sobremesa</p><p>Fruta</p><p><strong>Suco</strong></p><p>Uva</p>",
			wantItems: []Item{item("guarnicao", "Farofa"), item("sobremesa", "Fruta"), item("suco", "Uva")},
		},
		{
			name:      "Suco as a drink",
			html:      "<p><strong>Pão</strong></p><p>Pão Francês</p><p><strong>Bebida</strong></p><p>Café</p><p>Suco</p><p>Leite</p><p><strong>Fruta</strong></p><p>Melancia</p>",
			wantItems: []Item{item("pao", "Pão Francês"), item("bebida", "Café"), item("bebida", "Suco"), item("bebida", "Leite"), item("fruta", "Melancia")},
		},
		{
			name:      "no title before a line that is only for the other campus",
			html:      "<p><strong>Opção</strong></p><p>Ovo</p><p>Guarnição</p><p>Maruípe: Farofa</p><p><strong>Suco</strong></p><p>Uva</p>",
			wantItems: []Item{item("opcao", "Ovo"), item("opcao", "Guarnição"), item("suco", "Uva")},
		},
		{
			name:        "Fruta in a special meal",
			html:        "<p><strong>Ceia de Natal</strong></p><p>Rabanada</p><p>Fruta</p><p>Panetone</p><p><strong>Suco</strong></p><p>Uva</p>",
			wantItems:   []Item{{Component: "outro", SectionTitle: "Ceia de Natal", Dish: dish("Rabanada")}, {Component: "outro", SectionTitle: "Ceia de Natal", Dish: dish("Fruta")}, {Component: "outro", SectionTitle: "Ceia de Natal", Dish: dish("Panetone")}, item("suco", "Uva")},
			wantUnknown: []string{"Ceia de Natal"},
		},
		{
			name:      "only the Goiabeiras line of a per-campus dish",
			html:      "<p><strong>Sobremesa</strong></p><p>Goiabeiras: Melancia</p><p>Maruípe: Pé de Moleque</p><p>MARUIPE : Paçoca</p><p>Maruípe - Cocada</p><p>GOIABEIRAS – Pera</p>",
			wantItems: []Item{item("sobremesa", "Melancia"), item("sobremesa", "Pera")},
		},
		{
			name:      "prefix naming both campuses is shared",
			html:      "<p><strong>Sobremesa</strong></p><p>Goiabeiras e Maruípe: Melancia</p><p>Maruipe e Goiabeiras - Banana</p>",
			wantItems: []Item{item("sobremesa", "Melancia"), item("sobremesa", "Banana")},
		},
		{
			name:      "dish starting with an asterisk is not a footnote",
			html:      "<p><strong>Opção</strong></p><p>*Lasanha de Berinjela</p><p>* Quibe de Abóbora</p><p>***Torta de Legumes</p><p>Grão-de-bico</p>",
			wantItems: []Item{item("opcao", "*Lasanha de Berinjela"), item("opcao", "* Quibe de Abóbora"), {Component: "opcao", Dish: Dish{Name: "Torta de Legumes", Key: "torta de legumes", Unknown: []string{"***"}}}, item("opcao", "Grão-de-bico")},
		},
		{
			name:      "after the blank paragraph, asterisk lines are the legend",
			html:      "<p><strong>Suco</strong></p><p>Caju</p><p> </p><p>* Sujeito a mudanças.</p><p>Pedimos desculpas.</p>",
			wantItems: []Item{item("suco", "Caju")},
		},
		{
			name:      "a legend without a space closes the menu and gives the marks",
			html:      "<p><strong>Opção</strong></p><p>Tutu***</p><p>***Preparação vegetariana.</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"vegetariano"}}}},
		},
		{
			name:      "a mark the legend does not explain gives no tag",
			html:      "<p><strong>Opção</strong></p><p>Tutu****</p><p> </p><p>*** Preparação vegana.</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Unknown: []string{"****"}}}},
		},
		{
			name:      "an option note without the space is not a dish",
			html:      "<p><strong>Opção</strong></p><p>Tutu****</p><p> </p><p>****Será ofertada opção vegetariana da preparação.</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"tem opção vegetariana"}}}},
		},
		{
			name: "a note without the space under its dish does not cut the menu",
			html: "<p><strong>Opção</strong></p><p>Tutu***</p><p>***Preparação vegana.</p><p><strong>Suco</strong></p><p>Caju</p>",
			wantItems: []Item{
				{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"vegano"}}},
				item("suco", "Caju"),
			},
		},
		{
			name: "a generic dish after its marker is kept and explains nothing",
			html: "<p><strong>Prato Principal</strong></p><p>Frango</p><p> </p><p><strong>Opção</strong></p><p>*** Prato Vegetariano</p><p><strong>Suco</strong></p><p>Caju***</p>",
			wantItems: []Item{
				item("prato_principal", "Frango"),
				{Component: "opcao", Dish: Dish{Name: "Prato Vegetariano", Key: "prato vegetariano", Unknown: []string{"***"}}},
				{Component: "suco", Dish: Dish{Name: "Caju", Key: "caju", Unknown: []string{"***"}}},
			},
		},
		{
			name:      "a note after a blank paragraph does not cut the menu",
			html:      "<p><strong>Opção</strong></p><p>Tutu***</p><p> </p><p>***Preparação vegana.</p><p><strong>Suco</strong></p><p>Caju</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"vegano"}}}, item("suco", "Caju")},
		},
		{
			name:      "dishes after a note are kept with a blank paragraph before",
			html:      "<p><strong>Salada</strong></p><p>Alface</p><p> </p><p><strong>Guarnição</strong></p><p>Tutu****</p><p>****Será ofertada opção vegetariana da preparação.</p><p>Farofa</p>",
			wantItems: []Item{item("salada", "Alface"), {Component: "guarnicao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"tem opção vegetariana"}}}, item("guarnicao", "Farofa")},
		},
		{
			name:      "a second menu that starts with a new section changes nothing",
			html:      "<p><strong>Opção</strong></p><p>Tutu***</p><p>*** Preparação vegana.</p><p><strong>Salada</strong></p><p>Alface</p><p><strong>Opção</strong></p><p>Lasanha</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"vegano"}}}},
		},
		{
			name:      "a bold legend",
			html:      "<p><strong>Opção</strong></p><p>Tutu***</p><p> </p><p><strong>*** Preparação vegana.</strong></p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"vegano"}}}},
		},
		{
			name:      "a legend above the menu",
			html:      "<p>*** Preparação vegana.</p><p><strong>Opção</strong></p><p>Tutu***</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"vegano"}}}},
		},
		{
			name:      "a short legend without a blank paragraph",
			html:      "<p><strong>Opção</strong></p><p>Tutu***</p><p>Arroz****</p><p>*** Vegano</p><p>**** Vegetariano</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"vegano"}}}, {Component: "opcao", Dish: Dish{Name: "Arroz", Key: "arroz", Tags: []string{"vegetariano"}}}},
		},
		{
			name:      "a short legend without a space",
			html:      "<p><strong>Opção</strong></p><p>Tutu***</p><p>Arroz****</p><p> </p><p>***Vegano</p><p>****Vegetariano</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"vegano"}}}, {Component: "opcao", Dish: Dish{Name: "Arroz", Key: "arroz", Tags: []string{"vegetariano"}}}},
		},
		{
			name:      "an option note does not close a menu that repeats a section",
			html:      "<p><strong>Opção</strong></p><p>Tutu****</p><p>**** Será ofertada opção vegetariana da preparação.</p><p><strong>Guarnição</strong></p><p>Farofa</p><p><strong>Opção</strong></p><p>Lasanha</p><p><strong>Suco</strong></p><p>Caju</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"tem opção vegetariana"}}}, item("guarnicao", "Farofa"), item("opcao", "Lasanha"), item("suco", "Caju")},
		},
		{
			name: "a generic dish does not explain the marker of the one above",
			html: "<p><strong>Opção</strong></p><p>Tutu***</p><p>*** Prato Vegetariano</p>",
			wantItems: []Item{
				{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Unknown: []string{"***"}}},
				{Component: "opcao", Dish: Dish{Name: "Prato Vegetariano", Key: "prato vegetariano", Unknown: []string{"***"}}},
			},
		},
		{
			name:      "a mark affirmed and denied gives no tag",
			html:      "<p><strong>Opção</strong></p><p>Tutu***</p><p> </p><p>*** Preparação vegana.</p><p>*** Não é preparação vegana.</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Unknown: []string{"***"}}}},
		},
		{
			name:       "a notice about dishes is not a legend",
			html:       "<p>* Preparações suspensas hoje.</p>",
			wantNotice: "Preparações suspensas hoje.",
		},
		{
			name:      "text after the legend closes the menu",
			html:      "<p><strong>Opção</strong></p><p>Tutu***</p><p> </p><p>*** Preparação vegana.</p><p>Jantar</p><p><strong>Salada</strong></p><p>Alface***</p><p> </p><p>*** Preparação vegetariana.</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"vegano"}}}},
		},
		{
			name: "a legend in the plural and without spaces",
			html: "<p><strong>Opção</strong></p><p>Tutu***</p><p>Arroz****</p><p> </p><p>***Preparações veganas</p><p>****Opção vegetariana</p>",
			wantItems: []Item{
				{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"vegano"}}},
				{Component: "opcao", Dish: Dish{Name: "Arroz", Key: "arroz", Tags: []string{"tem opção vegetariana"}}},
			},
		},
		{
			name: "a note under its dish does not cut the menu",
			html: "<p><strong>Opção</strong></p><p>Tutu****</p><p>**** Será ofertada opção vegetariana da preparação.</p><p><strong>Suco</strong></p><p>Caju</p>",
			wantItems: []Item{
				{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"tem opção vegetariana"}}},
				item("suco", "Caju"),
			},
		},
		{
			name: "dishes after a note in the last section are kept",
			html: "<p><strong>Guarnição</strong></p><p>Tutu****</p><p>**** Será ofertada opção vegetariana da preparação.</p><p>Farofa</p>",
			wantItems: []Item{
				{Component: "guarnicao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"tem opção vegetariana"}}},
				item("guarnicao", "Farofa"),
			},
		},
		{
			name: "a second menu after the legend changes nothing",
			html: "<p><strong>Opção</strong></p><p>Tutu***</p><p> </p><p>*** Preparação vegana.</p><p> </p>" +
				"<p><strong>Opção</strong></p><p>Lasanha***</p><p> </p><p>*** Preparação vegetariana.</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"vegano"}}}},
		},
		{
			name:      "a second menu without blank paragraphs changes nothing",
			html:      "<p><strong>Opção</strong></p><p>Tutu***</p><p>*** Preparação vegana.</p><p><strong>Opção</strong></p><p>Lasanha***</p><p>*** Preparação vegetariana.</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Tags: []string{"vegano"}}}},
		},
		{
			name:      "a mark explained in two ways gives no tag",
			html:      "<p><strong>Opção</strong></p><p>Tutu***</p><p> </p><p>*** Preparação vegetariana.</p><p>*** Preparação vegana.</p>",
			wantItems: []Item{{Component: "opcao", Dish: Dish{Name: "Tutu", Key: "tutu", Unknown: []string{"***"}}}},
		},
		{
			name:      "bold text after the footnotes does not reopen the menu",
			html:      "<p><strong>Suco</strong></p><p>Caju</p><p>* Cardápio sujeito a alterações.</p><p><strong>Atenção</strong></p><p>Horário de funcionamento: 11h às 14h</p>",
			wantItems: []Item{item("suco", "Caju")},
		},
		{
			name:       "notice in bold is still a notice",
			html:       "<p><strong>Não será servido jantar hoje devido à greve.</strong></p>",
			wantNotice: "Não será servido jantar hoje devido à greve.",
		},
		{
			name:      "dishes split by <br> in one paragraph",
			html:      "<p><strong>Bebida</strong></p><p>Café<br/>Café com Leite</p>",
			wantItems: []Item{item("bebida", "Café"), item("bebida", "Café com Leite")},
		},
		{
			name:      "section title in <b>",
			html:      "<p><b>Sobremesa</b></p><p>Banana</p>",
			wantItems: []Item{item("sobremesa", "Banana")},
		},
		{
			name:      "text after the footnotes is ignored",
			html:      "<p><strong>Suco</strong></p><p>Caju</p><p>*** Preparação vegana.</p><p>Bom apetite!</p>",
			wantItems: []Item{item("suco", "Caju")},
		},
		{
			name:      "heading before a full menu is not a notice",
			html:      "<p>Cardápio especial de Natal</p><p><strong>Sobremesa</strong></p><p>Rabanada</p>",
			wantItems: []Item{item("sobremesa", "Rabanada")},
		},
		{
			name:      "section title with a colon",
			html:      "<p><strong>Salada:</strong></p><p>Alface</p>",
			wantItems: []Item{item("salada", "Alface")},
		},
		{
			name:      "section title split in two strong tags",
			html:      "<p><strong>Prato</strong> <strong>Principal</strong></p><p>Lagarto</p>",
			wantItems: []Item{item("prato_principal", "Lagarto")},
		},
		{
			name:      "lines with no dish name are dropped",
			html:      "<p><strong>Opção</strong></p><p>(vegano)</p><p>Tofu</p>",
			wantItems: []Item{item("opcao", "Tofu")},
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

func TestComponentOf(t *testing.T) {
	tests := []struct {
		title  string
		want   string
		wantOK bool
	}{
		{"Salada", "salada", true},
		{"Saladas", "salada", true}, // #153
		{"SALADAS", "salada", true},
		{"Prato principal", "prato_principal", true},
		{"Pratos Principais", "prato_principal", true},
		{"OPÇÃO", "opcao", true},
		{"Opções", "opcao", true},
		{"Guarnições", "guarnicao", true},
		{"Pães", "pao", true},
		{"Sobremesas", "sobremesa", true},
		{"Bebidas", "bebida", true},
		{"Sucos", "suco", true},
		{"Frutas", "fruta", true},
		{"Complementos", "complemento", true},
		{"Acompanhamentos", "acompanhamento", true},
		{"Lanches", "", false},
		{"Opções veganas", "", false},
		{"s", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			got, ok := ComponentOf(tt.title)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("ComponentOf(%q) = %q, %v; want %q, %v", tt.title, got, ok, tt.want, tt.wantOK)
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
		{"Almoço (Goiabeiras e Maruipe) - 30/11/2026", Almoco, "2026-11-30", false},
		{"Jantar - 5/12/26", Jantar, "2026-12-05", false},
		{"Almoço-30/11/26", Almoco, "2026-11-30", false},
		{"Almoço (Goiabeiras) - 03/12/26", Almoco, "2026-12-03", false},
		{"Almoço (Maruípe) - 03/12/26", "", "", true},
		{"Funcionamento do desjejum dos RUs de Goiabeiras e Maruípe em 30/11/26", "", "", true},
		{"Jantar - 130/11/26", "", "", true},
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
	t.Run("same: colon after an unknown section title", func(t *testing.T) {
		a, _, _ := ParseBody(body(t, "<p><strong>Ceia de Natal</strong></p><p>Rabanada</p><p><strong>Suco</strong></p><p>Uva</p>"))
		b, _, _ := ParseBody(body(t, "<p><strong>Ceia de Natal:</strong></p><p>Rabanada</p><p><strong>Suco</strong></p><p>Uva</p>"))
		if Hash(a) != Hash(b) {
			t.Error("hash changed, want equal")
		}
	})
	t.Run("same: accents of unknown tags", func(t *testing.T) {
		a := []Item{item("prato_principal", "Sassami (contém glúten e traços de soja)")}
		b := []Item{item("prato_principal", "Sassami (contem gluten e tracos de soja)")}
		if Hash(a) != Hash(b) {
			t.Error("hash changed, want equal")
		}
	})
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

func page(t *testing.T, rows ...string) *goquery.Document {
	t.Helper()
	var b strings.Builder
	b.WriteString(`<div id="block-system-main"><div class="view-content">`)
	for _, r := range rows {
		b.WriteString(r)
	}
	b.WriteString(`</div></div>`)
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func row(title, content, body string) string {
	attr := ""
	if content != "" {
		attr = ` <span content="` + content + `"></span>`
	}
	return `<div><div class="views-field-title"><span class="field-content">` + title + attr +
		`</span></div><div class="views-field-body"><div class="field-content">` + body + `</div></div></div>`
}

func TestParseDayPageRows(t *testing.T) {
	const menu = "<p><strong>Suco</strong></p><p>Caju</p>"
	caju := []Item{item("suco", "Caju")}
	tests := []struct {
		name        string
		rows        []string
		want        []Menu
		wantSkipped []string
		wantErr     error
	}{
		{
			name: "announcement among menus is skipped, not an error",
			rows: []string{
				row("Funcionamento do desjejum dos RUs em 30/11/26", "", "<p>Aviso</p>"),
				row("Almoço - 30/11/26", "2026-11-30T00:00:00-03:00", menu),
			},
			want:        []Menu{{Date: "2026-11-30", Kind: Almoco, Items: caju}},
			wantSkipped: []string{"Funcionamento do desjejum dos RUs em 30/11/26"},
		},
		{
			name: "content date is used when the title has none",
			rows: []string{row("Almoço (Goiabeiras e Maruipe)", "2026-11-30T00:00:00-03:00", menu)},
			want: []Menu{{Date: "2026-11-30", Kind: Almoco, Items: caju}},
		},
		{
			name: "content in UTC is converted to São Paulo",
			rows: []string{row("Jantar - 29/11/26", "2026-11-30T02:00:00Z", menu)},
			want: []Menu{{Date: "2026-11-29", Kind: Jantar, Items: caju}},
		},
		{
			name: "malformed content falls back to the title",
			rows: []string{row("Jantar - 01/12/26", "segunda-feira", menu)},
			want: []Menu{{Date: "2026-12-01", Kind: Jantar, Items: caju}},
		},
		{
			name:        "Maruípe-only menu is skipped",
			rows:        []string{row("Almoço (Maruípe) - 03/12/26", "2026-12-03T00:00:00-03:00", menu)},
			wantSkipped: []string{"Almoço (Maruípe) - 03/12/26"},
		},
		{
			name: "meal without any date is an error, the others are kept",
			rows: []string{
				row("Almoço (Goiabeiras e Maruipe)", "", menu),
				row("Jantar - 30/11/26", "", menu),
			},
			want:    []Menu{{Date: "2026-11-30", Kind: Jantar, Items: caju}},
			wantErr: ErrNoDate,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, skipped, err := ParseDayPage(page(t, tt.rows...))
			if !errors.Is(err, tt.wantErr) || (err != nil) != (tt.wantErr != nil) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("menus (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantSkipped, skipped); diff != "" {
				t.Errorf("skipped (-want +got):\n%s", diff)
			}
		})
	}
}
