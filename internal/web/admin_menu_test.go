package web

import (
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/today"
)

func TestMenuItems(t *testing.T) {
	items, err := menuItems("Prato principal: Frango grelhado (sem lactose)\n\n  OPÇÃO :  Grão-de-bico ***\nOutro (Ceia de Natal): Peru assado\n")
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Component, Section, Name string
		Tags                     []string
	}
	var got []row
	for _, it := range items {
		got = append(got, row{it.Component, it.SectionTitle, it.Dish.Name, it.Dish.Tags})
	}
	want := []row{
		{"prato_principal", "", "Frango grelhado", []string{"sem lactose"}},
		{"opcao", "", "Grão-de-bico", []string{"vegano"}},
		{"outro", "Ceia de Natal", "Peru assado", nil},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("menuItems (-want +got):\n%s", diff)
	}

	long := strings.Repeat("Salada: Alface\n", maxMenuLines+1)
	for _, tt := range []struct{ name, text, want string }{
		{"no colon", "Salada: Alface\nFrango", "Linha 2: escreva “Componente: prato”."},
		{"unknown component", "Prato pricipal: Frango", "Linha 1: não conhecemos o componente “Prato pricipal”."},
		{"no dish", "Salada:   (vegano)", "Linha 1: falta o prato."},
		{"too many", long, "são no máximo 40 pratos."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := menuItems(tt.text)
			var le errMenuLine
			if !errors.As(err, &le) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
	if items, err := menuItems("  \n"); err != nil || len(items) != 0 {
		t.Errorf("blank text = %v, %v", items, err)
	}
}

func TestMenuTextRoundTrip(t *testing.T) {
	m := today.Meal{Items: []today.Item{
		{Label: "Prato principal", Name: "Frango", Tags: []string{"sem lactose"}},
		{Label: "Ceia de Natal", Name: "Peru"},
	}}
	text := menuText(m)
	if text != "Prato principal: Frango (sem lactose)\nOutro (Ceia de Natal): Peru\n" {
		t.Errorf("menuText = %q", text)
	}
	if items, err := menuItems(text); err != nil || len(items) != 2 || items[1].SectionTitle != "Ceia de Natal" || items[0].Dish.Tags[0] != "sem lactose" {
		t.Errorf("round trip = %+v, %v", items, err)
	}
}

// An item saved as "outro" before the scraper knew the plural (#153) opens in
// the editor under its own title, and saving it fixes the component.
func TestMenuTextPluralSection(t *testing.T) {
	text := menuText(today.Meal{Items: []today.Item{{Label: "Saladas", Name: "Chicória"}}})
	if text != "Saladas: Chicória\n" {
		t.Errorf("menuText = %q", text)
	}
	items, err := menuItems(text)
	if err != nil || len(items) != 1 || items[0].Component != "salada" || items[0].SectionTitle != "" {
		t.Errorf("menuItems = %+v, %v", items, err)
	}
}

func (f loginFixture) postMenu(t *testing.T, cookie *http.Cookie, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(f.get(t, cookie, "/perfil").Body.String())
	if m == nil {
		t.Fatal("no csrf_token")
	}
	form.Set("csrf_token", html.UnescapeString(m[1]))
	req := httptest.NewRequest(http.MethodPost, "/admin/cardapio", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func TestAdminMenuEdit(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t) // 12-01 lunch v2: frango (sem lactose) and a <script> dessert
	f.signUpLeo(t)
	ana, leo := f.signIn(t, "ana.l", anaPassword), f.signIn(t, "leo_ec", leoPassword)

	rec := f.get(t, ana, "/admin/cardapio?dia=2026-12-01&refeicao=almoco")
	page := html.UnescapeString(rec.Body.String())
	if rec.Code != http.StatusOK || !strings.Contains(page, "<h1>Almoço de 1 de dezembro</h1>") ||
		!strings.Contains(page, "Prato principal: Frango grelhado (sem lactose)\nSobremesa: <script>alert(1)</script>\n</textarea>") {
		t.Fatalf("editor = %d:\n%s", rec.Code, page)
	}
	if strings.Contains(rec.Body.String(), "<script>alert") {
		t.Error("a dish name was not escaped")
	}
	for _, q := range []string{"dia=ontem&refeicao=almoco", "dia=2026-12-01&refeicao=ceia"} {
		if code := f.get(t, ana, "/admin/cardapio?"+q).Code; code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", q, code)
		}
	}
	if code := f.get(t, leo, "/admin/cardapio?dia=2026-12-01&refeicao=almoco").Code; code != http.StatusForbidden {
		t.Errorf("a user opens the editor: %d", code)
	}
	if code := f.postMenu(t, leo, url.Values{"dia": {"2026-12-01"}, "refeicao": {"almoco"}, "cardapio": {"Salada: Couve"}}).Code; code != http.StatusForbidden {
		t.Errorf("a user saves a menu: %d", code)
	}

	// The meal page links admins to the editor.
	if !strings.Contains(f.get(t, ana, "/refeicoes/1").Body.String(), `href="/admin/cardapio?dia=2026-12-01&amp;refeicao=almoco">Editar cardápio</a>`) {
		t.Error("the meal page lacks the editor link for admins")
	}
	if strings.Contains(f.get(t, leo, "/refeicoes/1").Body.String(), "Editar cardápio") {
		t.Error("a user sees the editor link")
	}

	save := func(text, notice string) *httptest.ResponseRecorder {
		return f.postMenu(t, ana, url.Values{"dia": {"2026-12-01"}, "refeicao": {"almoco"}, "cardapio": {text}, "aviso": {notice}})
	}
	rec = save("Prato principal: Peixe empanado\nSobremesa: Banana", "")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/cardapio?dia=2026-12-01&refeicao=almoco&salvo=nova" {
		t.Fatalf("save = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM menu_versions WHERE meal_id = 1 AND is_current = 1 AND source = 'admin' AND created_by = 1 AND version_no = 3`); n != 1 {
		t.Error("no current admin version")
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM audit_log WHERE action = 'menu.edit' AND actor_id = 1`); n != 1 {
		t.Error("the edit is not in the audit log")
	}
	if !strings.Contains(f.get(t, ana, rec.Header().Get("Location")).Body.String(), "Cardápio salvo como versão nova.") {
		t.Error("the editor does not confirm the save")
	}
	if loc := save("prato principal: PEIXE EMPANADO\nsobremesa: banana", "").Header().Get("Location"); !strings.HasSuffix(loc, "salvo=nomes") {
		t.Errorf("same content, other spelling = %q, want salvo=nomes", loc)
	}

	for _, tt := range []struct{ name, text, notice, want string }{
		{"bad line", "Sobremesa: Banana\nCafé", "", "Linha 2: escreva “Componente: prato”."},
		{"nothing", " ", " ", "Escreva pelo menos um prato ou um aviso."},
		{"notice too long", "Sobremesa: Banana", strings.Repeat("a", 2001), "O aviso pode ter até 2000 caracteres."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := save(tt.text, tt.notice)
			page := html.UnescapeString(rec.Body.String())
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(page, tt.want) {
				t.Errorf("= %d, lacks %q", rec.Code, tt.want)
			}
			if !strings.Contains(page, ">"+tt.text+"</textarea>") {
				t.Error("the text was not kept")
			}
		})
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM menu_versions WHERE meal_id = 1`); n != 3 {
		t.Errorf("%d versions after refused saves, want 3", n)
	}
}
