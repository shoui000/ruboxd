package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/scraper"
	"github.com/shoui000/ruboxd/internal/stats"
	"github.com/shoui000/ruboxd/internal/today"
)

// componentPlurals finish "1º entre …" on the dish page.
var componentPlurals = map[string]string{
	"pao":             "os pães",
	"complemento":     "os complementos",
	"bebida":          "as bebidas",
	"suco":            "os sucos",
	"fruta":           "as frutas",
	"salada":          "as saladas",
	"prato_principal": "os pratos principais",
	"opcao":           "as opções",
	"acompanhamento":  "os acompanhamentos",
	"guarnicao":       "as guarnições",
	"sobremesa":       "as sobremesas",
	"outro":           "os outros pratos",
}

// dishData is what the dish page shows (SPEC §5, mockups B-prato and
// B-prato-poucas).
type dishData struct {
	Detail     stats.DishDetail
	Component  string // "Opção"
	Others     []dishLink
	Score      string // "4,2"
	MealScore  string // "3,9"
	RankText   string // "1º entre as opções"
	Bands      []dishBand
	Servings   []dishServing
	Earlier    int // servings left out of the list (older than the last servingsShown)
	Comments   []dishComment
	MinRatings int
}

type dishBand struct {
	Label string // "★ 5"
	N     int64
	Pct   int64 // bar width in steps of 10
}

type dishServing struct {
	Date, Meal, Note, Score, Count, URL string
}

type dishComment struct {
	Username, Rating, When, Comment string
}

// handleDish shows dish {id} in ?componente= (default: the one it was
// served in last).
func (s *Server) handleDish(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.handleNotFound(w, r)
		return
	}
	det, err := s.stats.DishDetail(r.Context(), id, r.URL.Query().Get("componente"), meals.Today(s.clock.Now()))
	if errors.Is(err, stats.ErrDishNotFound) {
		s.handleNotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := dishData{
		Detail: det, Component: componentName(det.Component, det.SectionTitle), MinRatings: stats.MinRatings,
		// A ranked dish has at least MinRatings dish ratings, each from a
		// review of a meal that served it: the meal average has as many.
		Score: formatAvgStars(det.DishAvgX2), MealScore: formatAvgStars(det.MealAvgX2),
	}
	if det.Rank > 0 {
		d.RankText = strconv.Itoa(det.Rank) + "º entre " + componentPlurals[det.Component]
	}
	for _, c := range det.Components {
		if c != det.Component {
			d.Others = append(d.Others, dishLink{Label: componentName(c, ""), URL: dishURL(id, c)})
		}
	}
	var top int64
	for _, n := range det.Bands {
		top = max(top, n)
	}
	for i := 4; i >= 0; i-- {
		d.Bands = append(d.Bands, dishBand{Label: "★ " + strconv.Itoa(i+1), N: det.Bands[i], Pct: barStep(det.Bands[i], top)})
	}
	for i, sv := range det.Servings {
		if i == servingsShown {
			d.Earlier = len(det.Servings) - servingsShown
			break
		}
		d.Servings = append(d.Servings, servingRow(sv))
	}
	for _, c := range det.Comments {
		d.Comments = append(d.Comments, dishComment{
			Username: c.Username, Rating: formatStars(c.RatingX2), Comment: c.Comment,
			When: mealWhen(c.Date, c.Kind),
		})
	}
	p := s.pageFor(r, det.Name, "pratos")
	p.Data = d
	s.page(w, r, http.StatusOK, "dish", p)
}

// servingsShown is how many recent servings the dish page lists.
const servingsShown = 20

// dishURL is the address of a dish's page in a component.
func dishURL(id int64, component string) string {
	return "/pratos/" + strconv.FormatInt(id, 10) + "?" + url.Values{"componente": {component}}.Encode()
}

// barStep sizes a bar against the largest value: 0 for nothing, else a
// multiple of 10 from 10 to 100 (the .bar-N classes; no inline style).
func barStep(n, top int64) int64 {
	if n <= 0 || top <= 0 {
		return 0
	}
	return max(10, (n*10+top/2)/top*10)
}

// mealWhen is "almoço de 30 nov.".
func mealWhen(date string, kind scraper.Kind) string {
	label := strings.ToLower(today.KindLabel(kind))
	t, err := time.ParseInLocation(meals.DateLayout, date, meals.Location)
	if err != nil {
		return label
	}
	return label + " de " + shortDate(t)
}

// servingRow is a line of "Quando foi servido": the meal's average shows
// only from MinRatings reviews, as in the ranking.
func servingRow(sv stats.Serving) dishServing {
	row := dishServing{Meal: strings.ToLower(today.KindLabel(sv.Kind)), Score: "—", URL: mealURL(sv.MealID, 1)}
	if t, err := time.ParseInLocation(meals.DateLayout, sv.Date, meals.Location); err == nil {
		row.Date = shortDate(t)
	}
	v := strconv.FormatInt(sv.VersionNo, 10)
	switch {
	case sv.Versions <= 1:
		row.Note = "cardápio sem alteração"
	case !sv.Current:
		row.Note = "estava na versão " + v + ", depois trocada"
	case sv.VersionNo > 1:
		row.Note = "servido na versão " + v + " (trocado às " + hhmm(sv.ChangedAt) + ")"
	default:
		row.Note = "versão " + v + " de " + strconv.FormatInt(sv.Versions, 10)
	}
	if sv.ReviewCount >= stats.MinRatings {
		row.Score = formatAvgStars(sv.AvgX2)
	}
	switch sv.ReviewCount {
	case 0:
		row.Count = "sem avaliações"
	case 1:
		row.Count = "1 aval."
	default:
		row.Count = strconv.FormatInt(sv.ReviewCount, 10) + " aval."
	}
	return row
}
