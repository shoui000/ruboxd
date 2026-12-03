package web

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/stats"
	"github.com/shoui000/ruboxd/internal/today"
)

// dishesData is what the Pratos page shows (SPEC §5, mockups B-pratos and
// B-pratos-refeicao).
type dishesData struct {
	Total      int
	Query      string
	Component  string // "" for all
	ByMeal     bool
	Filters    []dishLink
	Sorts      []dishLink
	Rows       []dishRow
	MinRatings int
}

// dishLink is a component filter or a sort option.
type dishLink struct {
	Label, URL string
	Current    bool
}

// dishRow is one line of the ranking.
type dishRow struct {
	Rank      string // "1", or "–" without a rank
	Component string // "Opção"
	Name      string
	Meta      string // "servido 6 vezes · último 30 nov."
	Tags      []string
	Score     string // "4,2", or "—"
	Count     string // "38 aval.", "2 avaliações"
	Ranked    bool
	URL       string // the dish page in this component
}

// handleDishes shows the dish ranking: ?q= searches, ?componente= filters
// and ?ordem=refeicao ranks by the meals' overall rating.
func (s *Server) handleDishes(w http.ResponseWriter, r *http.Request) {
	all, err := s.stats.Dishes(r.Context(), meals.Today(s.clock.Now()))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	q := r.URL.Query()
	components := stats.Components(all)
	d := dishesData{
		Total:      stats.DistinctDishes(all),
		Query:      q.Get("q"),
		ByMeal:     q.Get("ordem") == "refeicao",
		MinRatings: stats.MinRatings,
	}
	if c := q.Get("componente"); slices.Contains(components, c) {
		d.Component = c
	}
	by := stats.ByDish
	if d.ByMeal {
		by = stats.ByMeal
	}

	d.Filters = append(d.Filters, dishLink{Label: "Todos", URL: d.url(d.Query, "", d.ByMeal), Current: d.Component == ""})
	for _, c := range components {
		d.Filters = append(d.Filters, dishLink{Label: componentName(c, ""), URL: d.url(d.Query, c, d.ByMeal), Current: c == d.Component})
	}
	d.Sorts = []dishLink{
		{Label: "Nota do prato", URL: d.url(d.Query, d.Component, false), Current: !d.ByMeal},
		{Label: "Nota da refeição", URL: d.url(d.Query, d.Component, true), Current: d.ByMeal},
	}
	for _, rk := range stats.Rank(all, by, d.Component, d.Query) {
		d.Rows = append(d.Rows, dishRowFor(rk))
	}
	p := s.pageFor(r, "Pratos", "pratos")
	p.Data = d
	s.page(w, r, http.StatusOK, "dishes", p)
}

// url is the address of the Pratos page with the given choices.
func (dishesData) url(query, component string, byMeal bool) string {
	v := url.Values{}
	if query != "" {
		v.Set("q", query)
	}
	if component != "" {
		v.Set("componente", component)
	}
	if byMeal {
		v.Set("ordem", "refeicao")
	}
	if len(v) == 0 {
		return "/pratos"
	}
	return "/pratos?" + v.Encode()
}

// componentName is the Portuguese name of a component; unknown sections
// keep their title, and without one they are "Outros".
func componentName(component, sectionTitle string) string {
	if l := today.ComponentLabel(component, sectionTitle); l != "" {
		return l
	}
	return "Outros"
}

func dishRowFor(rk stats.Ranked) dishRow {
	row := dishRow{
		Rank: "–", Component: componentName(rk.Component, rk.SectionTitle), Name: rk.Name, Tags: rk.Tags,
		Score: "—", Ranked: rk.Rank > 0, URL: dishURL(rk.DishID, rk.Component),
	}
	if rk.TimesServed == 1 {
		row.Meta = "servido 1 vez"
	} else {
		row.Meta = "servido " + strconv.Itoa(rk.TimesServed) + " vezes"
	}
	if t, err := time.ParseInLocation(meals.DateLayout, rk.LastServed, meals.Location); err == nil {
		row.Meta += " · último " + shortDate(t)
	}
	switch {
	case row.Ranked:
		row.Rank = strconv.Itoa(rk.Rank)
		row.Score = formatAvgStars(rk.ScoreX2)
		row.Count = strconv.FormatInt(rk.Count, 10) + " aval."
	case rk.Count == 0:
		row.Count = "sem avaliações"
	case rk.Count == 1:
		row.Count = "1 avaliação"
	default:
		row.Count = strconv.FormatInt(rk.Count, 10) + " avaliações"
	}
	return row
}
