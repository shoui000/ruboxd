package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/menus"
	"github.com/shoui000/ruboxd/internal/scraper"
	"github.com/shoui000/ruboxd/internal/today"
)

// Limits of a menu written by hand.
const (
	maxMenuLines  = 40
	maxMenuNotice = 2000
)

// menuEditData is the admin's menu editor (SPEC §2, "Pratos"): one dish per
// line as "Componente: Prato (tags)".
type menuEditData struct {
	Date, Kind string // the meal, as in the URL
	Title      string // "Almoço de 30 de novembro"
	Text       string
	Notice     string
	Error      string
	Saved      string
	Back       string // the Today page of the meal
}

var outroRe = regexp.MustCompile(`(?i)^outro\s*\((.+)\)$`)

// errMenuLine explains a line of the editor that cannot be read.
type errMenuLine struct {
	line int
	msg  string
}

func (e errMenuLine) Error() string { return fmt.Sprintf("Linha %d: %s", e.line, e.msg) }

// menuItems reads the editor: "Componente: Prato (tags)" per line, or
// "Outro (Título): Prato" for a section the site does not know. Blank lines
// are skipped.
func menuItems(text string) ([]scraper.Item, error) {
	var items []scraper.Item
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		n := i + 1
		head, dishText, ok := strings.Cut(line, ":")
		if !ok {
			return nil, errMenuLine{n, "escreva “Componente: prato”."}
		}
		head = strings.TrimSpace(head)
		it := scraper.Item{}
		if m := outroRe.FindStringSubmatch(head); m != nil {
			it.Component, it.SectionTitle = "outro", strings.TrimSpace(m[1])
		} else if c, ok := scraper.ComponentOf(head); ok {
			it.Component = c
		} else {
			return nil, errMenuLine{n, "não conhecemos o componente “" + head + "”. Para uma seção nova, use “Outro (" + head + "): prato”."}
		}
		d, ok := scraper.ParseDish(dishText)
		if !ok {
			return nil, errMenuLine{n, "falta o prato."}
		}
		it.Dish = d
		items = append(items, it)
		if len(items) > maxMenuLines {
			return nil, errMenuLine{n, fmt.Sprintf("são no máximo %d pratos.", maxMenuLines)}
		}
	}
	return items, nil
}

// menuText writes a meal's current menu in the editor's format.
func menuText(m today.Meal) string {
	var b strings.Builder
	for _, it := range m.Items {
		if _, ok := scraper.ComponentOf(it.Label); ok {
			b.WriteString(it.Label)
		} else {
			b.WriteString("Outro (" + it.Label + ")")
		}
		b.WriteString(": " + it.Name)
		for _, t := range it.Tags {
			b.WriteString(" (" + t + ")")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// menuMeal reads ?dia= and ?refeicao= (or the form). ok is false when the
// response was already written.
func (s *Server) menuMeal(w http.ResponseWriter, r *http.Request, date, kind string) (menuEditData, today.Meal, bool) {
	t, err := time.ParseInLocation(meals.DateLayout, date, meals.Location)
	k := scraper.Kind(kind)
	if err != nil || (k != scraper.Desjejum && k != scraper.Almoco && k != scraper.Jantar) {
		s.handleNotFound(w, r)
		return menuEditData{}, today.Meal{}, false
	}
	day, err := s.today.Load(r.Context(), date, s.clock.Now(), 0)
	if err != nil {
		s.serverError(w, r, err)
		return menuEditData{}, today.Meal{}, false
	}
	var meal today.Meal
	for _, m := range day.Meals {
		if m.Kind == k {
			meal = m
		}
	}
	d := menuEditData{
		Date: date, Kind: kind, Title: today.KindLabel(k) + " de " + longDate(t),
		Back: "/?" + url.Values{"dia": {date}, "refeicao": {kind}}.Encode(),
	}
	return d, meal, true
}

// savedMessages tell what saving the menu did.
var savedMessages = map[string]string{
	"nova":    "Cardápio salvo como versão nova.",
	"igual":   "Nada mudou: o cardápio já era este.",
	"nomes":   "Nomes dos pratos corrigidos.",
	"aviso":   "Aviso salvo.",
	"mantido": "Nada mudou.",
}

// handleMenuEdit shows the editor for ?dia= and ?refeicao=, filled with the
// current menu and notice.
func (s *Server) handleMenuEdit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d, meal, ok := s.menuMeal(w, r, q.Get("dia"), q.Get("refeicao"))
	if !ok {
		return
	}
	d.Text, d.Notice, d.Saved = menuText(meal), meal.Notice, savedMessages[q.Get("salvo")]
	s.menuEditPage(w, r, http.StatusOK, d)
}

func (s *Server) menuEditPage(w http.ResponseWriter, r *http.Request, status int, d menuEditData) {
	p := s.pageFor(r, "Editar cardápio · Admin", "")
	p.Data = d
	s.page(w, r, status, "admin_menu", p)
}

// handleMenuSave saves the menu written in the editor (source admin).
func (s *Server) handleMenuSave(w http.ResponseWriter, r *http.Request) {
	d, _, ok := s.menuMeal(w, r, r.PostFormValue("dia"), r.PostFormValue("refeicao"))
	if !ok {
		return
	}
	d.Text = r.PostFormValue("cardapio")
	d.Notice = strings.TrimSpace(r.PostFormValue("aviso"))
	items, err := menuItems(d.Text)
	var lineErr errMenuLine
	switch {
	case errors.As(err, &lineErr):
		d.Error = lineErr.Error()
	case err != nil:
		s.serverError(w, r, err)
		return
	case utf8.RuneCountInString(d.Notice) > maxMenuNotice:
		d.Error = "O aviso pode ter até 2000 caracteres."
	case len(items) == 0 && d.Notice == "":
		d.Error = "Escreva pelo menos um prato ou um aviso."
	}
	if d.Error != "" {
		s.menuEditPage(w, r, http.StatusUnprocessableEntity, d)
		return
	}
	m := scraper.Menu{Date: d.Date, Kind: scraper.Kind(d.Kind), Items: items, Notice: d.Notice}
	res, err := s.menus.SaveByAdmin(r.Context(), m, userFrom(r).ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	saved := map[menus.Result]string{
		menus.NewVersion: "nova", menus.Unchanged: "igual", menus.Renamed: "nomes", menus.NoticeOnly: "aviso",
	}[res]
	if saved == "" {
		saved = "mantido"
	}
	s.log.InfoContext(r.Context(), "menu edited", "date", d.Date, "kind", d.Kind, "result", saved, "admin_id", userFrom(r).ID)
	http.Redirect(w, r, "/admin/cardapio?"+url.Values{"dia": {d.Date}, "refeicao": {d.Kind}, "salvo": {saved}}.Encode(), http.StatusSeeOther)
}
