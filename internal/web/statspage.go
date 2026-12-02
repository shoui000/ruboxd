package web

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/stats"
	"github.com/shoui000/ruboxd/internal/today"
)

// statsData is what the Estatísticas page shows (SPEC §5, mockup
// B-estatisticas).
type statsData struct {
	Total      string // "1.284"
	Since      string // "8 set."
	Meals      []statsCard
	Days       []statsDay
	Chart      weekChart
	Social     []statsCard // alone, then with company
	SocialText string
	Highlights []statsDish // best, then worst, of the week
	MinRatings int
}

type statsCard struct {
	Label, Score, Count string
}

type statsDay struct {
	Label, Score string
	Pct          int // bar width in steps of 10
}

type statsDish struct {
	Label, Name, URL, When, Score string
}

// weekChart is the weekly line, drawn as inline SVG on the server: no
// script, and the colours come from CSS (ADR 0004).
type weekChart struct {
	Lines        []string // polyline points; a week without reviews breaks the line
	Dots         []chartPoint
	Last         chartPoint
	LastLabel    string
	Y5, Y3, Y1   int
	First, Final string      // "8 set.", "24 nov." (the first and last week)
	Label        string      // a summary, for screen readers
	Rows         []statsCard // the same data as a table (Label: week, Score)
	Empty        bool
}

type chartPoint struct{ X, Y int }

// Chart geometry (viewBox 320×150), as in the mockup.
const (
	chartX0, chartX1      = 30, 300
	chartTop, chartBottom = 10, 140
)

// handleStats shows the statistics of the meals up to today.
func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	o, err := s.stats.Overview(r.Context(), meals.Today(s.clock.Now()))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := statsData{Total: thousands(o.Total), MinRatings: stats.MinRatings}
	if o.Since != "" {
		d.Since = shortDate(dateOf(o.Since))
	}
	for _, k := range meals.Kinds {
		d.Meals = append(d.Meals, card(today.KindLabel(k), o.ByKind[k]))
	}
	for _, wd := range []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday, time.Sunday} {
		a := o.ByWeekday[wd]
		if wd == time.Sunday && a.Count == 0 {
			continue // the RU rarely opens on Sundays
		}
		day := statsDay{Label: weekdaysShort[wd], Score: "–"}
		if a.Count > 0 {
			day.Score = formatAvgStars(a.X2())
			day.Pct = scorePct(a.X2())
		}
		d.Days = append(d.Days, day)
	}
	d.Chart = chartOf(o.Weeks)
	d.Social = []statsCard{card("Sozinho", o.Alone), card("Acompanhado", o.Company)}
	d.SocialText = socialText(o.Alone, o.Company)
	if o.Best != nil {
		d.Highlights = append(d.Highlights, weekDish("Melhor prato da semana", o.Best))
	}
	if o.Worst != nil {
		d.Highlights = append(d.Highlights, weekDish("Pior prato da semana", o.Worst))
	}
	p := s.pageFor(r, "Estatísticas", "estatisticas")
	p.Data = d
	s.page(w, r, http.StatusOK, "stats", p)
}

func card(label string, a stats.Avg) statsCard {
	c := statsCard{Label: label, Score: "–", Count: "sem avaliações"}
	if a.Count > 0 {
		c.Score = formatAvgStars(a.X2())
		c.Count = thousands(a.Count) + " aval."
	}
	return c
}

func weekDish(label string, w *stats.WeekDish) statsDish {
	return statsDish{
		Label: label, Name: w.Name, URL: dishURL(w.DishID, w.Component), Score: formatAvgStars(w.X2()),
		When: mealWhen(w.Date, w.Kind) + " · " + strconv.FormatInt(w.Count, 10) + " aval.",
	}
}

// scorePct is the bar of an average from 1 to 5 stars, in steps of 10: the
// bar starts at 1, the lowest band.
func scorePct(x2 float64) int {
	p := int(math.Round((x2/2 - 1) / 4 * 10))
	return min(10, max(0, p)) * 10
}

// chartY is the height of an average (rating_x2) in the chart.
func chartY(x2 float64) int {
	return int(math.Round(chartBottom - (x2/2-1)/4*(chartBottom-chartTop)))
}

func chartOf(weeks []stats.Week) weekChart {
	c := weekChart{Y5: chartY(10), Y3: chartY(6), Y1: chartY(2), Empty: true}
	if len(weeks) == 0 {
		return c
	}
	c.First, c.Final = shortDate(dateOf(weeks[0].Start)), shortDate(dateOf(weeks[len(weeks)-1].Start))
	var line []string
	flush := func() {
		if len(line) > 1 {
			c.Lines = append(c.Lines, strings.Join(line, " "))
		}
		line = nil
	}
	for i, w := range weeks {
		row := statsCard{Label: shortDate(dateOf(w.Start)), Score: "–"}
		if w.Count > 0 {
			row.Score = formatAvgStars(w.X2())
		}
		c.Rows = append(c.Rows, row)
		if w.Count == 0 {
			flush()
			continue
		}
		pt := chartPoint{X: chartX0 + i*(chartX1-chartX0)/(len(weeks)-1), Y: chartY(w.X2())}
		line = append(line, fmt.Sprintf("%d,%d", pt.X, pt.Y))
		c.Dots = append(c.Dots, pt)
		c.Last, c.LastLabel, c.Empty = pt, formatAvgStars(w.X2()), false
	}
	flush()
	if c.Empty {
		c.Label = "Nenhuma avaliação nas últimas " + strconv.Itoa(len(weeks)) + " semanas."
	} else {
		c.Label = "Média semanal das últimas " + strconv.Itoa(len(weeks)) + " semanas, de " + c.First + " a " + c.Final +
			"; a última foi " + c.LastLabel + ". Os valores estão na tabela a seguir."
	}
	return c
}

// socialText compares eating alone and with company once both have
// MinRatings reviews.
func socialText(alone, company stats.Avg) string {
	if alone.Count < stats.MinRatings || company.Count < stats.MinRatings {
		return "Ainda há poucas avaliações para comparar."
	}
	diff := math.Round((company.X2()-alone.X2())/2*10) / 10 // stars, one decimal
	var amount string
	switch a := math.Abs(diff); {
	case a == 0:
		return "Sozinho ou acompanhado, a média é a mesma."
	case a == 0.5:
		amount = "meia estrela"
	case a < 2:
		amount = strings.Replace(strconv.FormatFloat(a, 'f', 1, 64), ".", ",", 1) + " estrela"
	default:
		amount = strings.Replace(strconv.FormatFloat(a, 'f', 1, 64), ".", ",", 1) + " estrelas"
	}
	if diff > 0 {
		return "Quem come acompanhado dá, em média, " + amount + " a mais."
	}
	return "Quem come acompanhado dá, em média, " + amount + " a menos."
}

// thousands formats n as "1.284".
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}

// dateOf parses a local meal date; a bad one is the zero time.
func dateOf(date string) time.Time {
	t, _ := time.ParseInLocation(meals.DateLayout, date, meals.Location)
	return t
}
