package scraper

import (
	"fmt"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestHasAnimal(t *testing.T) {
	for tag, want := range map[string]bool{
		"contém lactose":                      true,
		"contém glúten e ovos":                true,
		"não contém glúten, contém lactose":   true,
		"com lactose":                         true,
		"contém leite de vaca":                true,
		"contém glúten e não contém lactose":  false,
		"contém glúten, não contém lactose":   false,
		"contém glúten, sem lactose":          false,
		"não contém lactose":                  false,
		"pode conter leite":                   false,
		"contém traços de leite":              false,
		"contém leite de coco":                false,
		"contém manteiga de amendoim":         false,
		"contém leite de coco e queijo minas": true,
		"contém glúten":                       false,
		"vegano":                              false,
		"contém glúten / lactose":             true,
		"não contém glúten / lactose":         false,
		"lactose":                             true,
		"com leite":                           true,
		"contém requeijão":                    true,
		"contém glúten, zero lactose":         false,
		"contém glúten e livre de lactose":    false,
		"contém leite em pó de coco":          false,
		"contém ovo vegano":                   false,
		"Caju":                                false,
		"não contém glúten, possui lactose":   true,
		"não contém glúten, mas tem leite":    true,
		"não há lactose":                      false,
		"0% lactose":                          false,
		"contém ovos veganos":                 false,
		"contém gelatina vegetal":             false,
		"contém derivados lácteos":            true,
	} {
		if got := hasAnimal(tag); got != want {
			t.Errorf("hasAnimal(%q) = %v, want %v", tag, got, want)
		}
	}
}

func TestParseDish(t *testing.T) {
	tests := []struct {
		raw  string
		want Dish
	}{
		{"Laranja", Dish{Name: "Laranja", Key: "laranja"}},
		{
			"Lagarto ao Molho Madeira (contém glúten / não contém lactose)",
			Dish{Name: "Lagarto ao Molho Madeira", Key: "lagarto ao molho madeira", Tags: []string{"contém glúten", "não contém lactose"}},
		},
		{
			"Purê de Batata Doce (não contém glúten / não contém lactose)***",
			Dish{Name: "Purê de Batata Doce", Key: "pure de batata doce", Tags: []string{"não contém glúten", "não contém lactose", "vegano"}},
		},
		{
			"Torta de Canjiquinha (não contém glúten / contém lactose)****",
			Dish{Name: "Torta de Canjiquinha", Key: "torta de canjiquinha", Tags: []string{"não contém glúten", "contém lactose", "vegetariano"}},
		},
		{
			"Almôndegas ao Sugo  (Contém Glúten)",
			Dish{Name: "Almôndegas ao Sugo", Key: "almondegas ao sugo", Tags: []string{"contém glúten"}},
		},
		{" Café  ", Dish{Name: "Café", Key: "cafe"}},
		{"Farofa ** ", Dish{Name: "Farofa", Key: "farofa", Unknown: []string{"**"}}}, // unknown marker: dropped, reported
		{"Arroz Branco, Arroz Integral e Feijão ", Dish{Name: "Arroz Branco, Arroz Integral e Feijão", Key: "arroz branco, arroz integral e feijao"}},
		// Parentheses that are part of the name stay in the name and the key.
		{"Suco (Caju)", Dish{Name: "Suco (Caju)", Key: "suco (caju)"}},
		{"Suco (Goiaba)", Dish{Name: "Suco (Goiaba)", Key: "suco (goiaba)"}},
		{"Salada (alface c/ tomate)", Dish{Name: "Salada (alface c/ tomate)", Key: "salada (alface c/ tomate)"}},
		// "/" without spaces still splits a list of tags.
		{"Feijoada (contém glúten/não contém lactose)", Dish{Name: "Feijoada", Key: "feijoada", Tags: []string{"contém glúten", "não contém lactose"}}},
		// Asterisks before the tag parenthesis.
		{"Purê de Batata*** (não contém glúten)", Dish{Name: "Purê de Batata", Key: "pure de batata", Tags: []string{"não contém glúten", "vegano"}}},
		{"Suco (Caju)***", Dish{Name: "Suco (Caju)", Key: "suco (caju)", Tags: []string{"vegano"}}},
		// Duplicates and spellings of the same tag collapse into one.
		{"Tofu (vegano)***", Dish{Name: "Tofu", Key: "tofu", Tags: []string{"vegano"}}},
		{"Sassami (nao contem gluten)", Dish{Name: "Sassami", Key: "sassami", Tags: []string{"não contém glúten"}}},
		{"Sassami (não contém glúten / Não Contém Glúten)", Dish{Name: "Sassami", Key: "sassami", Tags: []string{"não contém glúten"}}},
		// Markers anywhere in the line.
		{"Suco*** (Caju)", Dish{Name: "Suco (Caju)", Key: "suco (caju)", Tags: []string{"vegano"}}},
		{"Purê*** de Batata", Dish{Name: "Purê de Batata", Key: "pure de batata", Tags: []string{"vegano"}}},
		{"***Lasanha de Berinjela", Dish{Name: "Lasanha de Berinjela", Key: "lasanha de berinjela", Tags: []string{"vegano"}}},
		{"*Lasanha", Dish{Name: "Lasanha", Key: "lasanha", Unknown: []string{"*"}}},
		{"Torta*****", Dish{Name: "Torta", Key: "torta", Unknown: []string{"*****"}}},
		// "sem …" is a tag only for known restrictions.
		{"Café (sem açúcar)", Dish{Name: "Café (sem açúcar)", Key: "cafe (sem acucar)"}},
		{"Pão (sem glúten)", Dish{Name: "Pão", Key: "pao", Tags: []string{"sem glúten"}}},
		// Pieces that are not tags go back to the name.
		{"Suco (contém glúten / Caju)", Dish{Name: "Suco (Caju)", Key: "suco (caju)", Tags: []string{"contém glúten"}}},
		// Feminine forms map to the canonical tag.
		{"Lasanha (vegetariana)****", Dish{Name: "Lasanha", Key: "lasanha", Tags: []string{"vegetariano"}}},
		{"Tofu (vegana)", Dish{Name: "Tofu", Key: "tofu", Tags: []string{"vegano"}}},
		// Not vegan if it also has something of animal origin (#200).
		{"Purê de Batata (não contém glúten / contém lactose)***", Dish{Name: "Purê de Batata", Key: "pure de batata", Tags: []string{"não contém glúten", "contém lactose"}, NotVegan: true}},
		{"Omelete (vegano / contém ovo)", Dish{Name: "Omelete", Key: "omelete", Tags: []string{"contém ovo"}, NotVegan: true}},
		{"Bolo (contém glúten e leite)***", Dish{Name: "Bolo", Key: "bolo", Tags: []string{"contém glúten e leite"}, NotVegan: true}},
		{"Purê (contém glúten / ovo)***", Dish{Name: "Purê (ovo)", Key: "pure (ovo)", Tags: []string{"contém glúten"}, NotVegan: true}},
		{"Omelete (vegano, contém ovo)", Dish{Name: "Omelete", Key: "omelete", Tags: []string{"contém ovo"}, NotVegan: true}},
		{"Purê (contém lactose e vegano)", Dish{Name: "Purê", Key: NormKey("Purê"), Tags: []string{"contém lactose"}, NotVegan: true}},
		{"Purê (não vegano / contém lactose)", Dish{Name: "Purê", Key: NormKey("Purê"), Tags: []string{"não vegano", "contém lactose"}}},
		{"Strogonoff (com frango vegano)***", Dish{Name: "Strogonoff", Key: NormKey("Strogonoff"), Tags: []string{"com frango vegano", "vegano"}}},
		{"Purê (contém lactose***", Dish{Name: "Purê (contém lactose", Key: NormKey("Purê (contém lactose"), NotVegan: true}},
		{"Purê - contém lactose***", Dish{Name: "Purê - contém lactose", Key: NormKey("Purê - contém lactose"), NotVegan: true}},
		{"Quibe (contém glúten / não contém lactose)***", Dish{Name: "Quibe", Key: "quibe", Tags: []string{"contém glúten", "não contém lactose", "vegano"}}},
		{"Quibe (pode conter lactose)***", Dish{Name: "Quibe", Key: "quibe", Tags: []string{"pode conter lactose", "vegano"}}},
		{"Lasanha (contém lactose)****", Dish{Name: "Lasanha", Key: "lasanha", Tags: []string{"contém lactose", "vegetariano"}}},
		{"Tutu (contém lactose / tem opção vegana)", Dish{Name: "Tutu", Key: "tutu", Tags: []string{"contém lactose", "tem opção vegana"}}},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			got, ok := ParseDish(tt.raw)
			if !ok {
				t.Fatalf("ParseDish(%q) not ok", tt.raw)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("ParseDish (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParseDishEmpty(t *testing.T) {
	for _, raw := range []string{"", "  ", "(vegano)", "***", "(não contém glúten)****"} {
		t.Run(fmt.Sprintf("%q", raw), func(t *testing.T) {
			if d, ok := ParseDish(raw); ok {
				t.Errorf("ParseDish(%q) = %+v, true; want ok=false", raw, d)
			}
		})
	}
}

func TestNormKey(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Prato Principal ", "prato principal"},
		{"GUARNIÇÃO", "guarnicao"},
		{"Opção", "opcao"},
		{"Pão", "pao"},
		{"Maruípe", "maruipe"},
		{"Filé de frango (sem lactose)***", "file de frango"},
		{"Suco (Caju)", "suco (caju)"},
		{"  ", ""},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := NormKey(tt.in); got != tt.want {
				t.Errorf("NormKey(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestNormKeyConcurrent guards against sharing transform state between
// goroutines; run with -race.
func TestNormKeyConcurrent(t *testing.T) {
	inputs := map[string]string{
		"Purê de Batata Doce": "pure de batata doce",
		"GUARNIÇÃO":           "guarnicao",
		"Almôndegas ao Sugo":  "almondegas ao sugo",
		"Maruípe":             "maruipe",
	}
	var wg sync.WaitGroup
	for in, want := range inputs {
		for range 50 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if got := NormKey(in); got != want {
					t.Errorf("NormKey(%q) = %q, want %q", in, got, want)
				}
			}()
		}
	}
	wg.Wait()
}
