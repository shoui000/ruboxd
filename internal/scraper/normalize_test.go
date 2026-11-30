package scraper

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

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
		{" Café  ", Dish{Name: "Café", Key: "cafe"}},
		{"Farofa ** ", Dish{Name: "Farofa", Key: "farofa"}}, // unknown marker: dropped, no tag
		{"Arroz Branco, Arroz Integral e Feijão ", Dish{Name: "Arroz Branco, Arroz Integral e Feijão", Key: "arroz branco, arroz integral e feijao"}},
		{"(vegano)", Dish{Name: "", Key: "", Tags: []string{"vegano"}}},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, ParseDish(tt.raw)); diff != "" {
				t.Errorf("ParseDish (-want +got):\n%s", diff)
			}
		})
	}
}

func TestNormKey(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Prato Principal ", "prato principal"},
		{"GUARNIÇÃO", "guarnicao"},
		{"Opção", "opcao"},
		{"Pão", "pao"},
		{"Maruípe", "maruipe"},
		{"Filé de frango (sem lactose)***", "file de frango"},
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
