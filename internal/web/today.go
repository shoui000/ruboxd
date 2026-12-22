package web

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/scraper"
	"github.com/shoui000/ruboxd/internal/stats"
	"github.com/shoui000/ruboxd/internal/today"
)

var (
	weekdaysPT   = [...]string{"domingo", "segunda-feira", "terça-feira", "quarta-feira", "quinta-feira", "sexta-feira", "sábado"}
	weekdaysAbbr = [...]string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"}
	monthsLong   = [...]string{"janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"}
)

// todayData is what the Today page shows (SPEC §11.3, mockups B-hoje and
// B-desktop-hoje).
type todayData struct {
	Day        today.Day
	Selected   scraper.Kind // tab shown on phones; desktop shows all three
	Weekday    string       // "segunda-feira"
	ShortDate  string       // "30 nov."
	LongDate   string       // "30 de novembro"
	Prev, Next string       // YYYY-MM-DD of the neighbour days
	IsToday    bool
	// Week is the row of day buttons on desktop (SPEC §11.3): Monday to
	// Friday of the week of the day shown, plus that day on a weekend.
	Week []weekDay
	// HasReviews tells whether any meal of the day has a review to list;
	// TabHasReviews, whether the selected one does.
	HasReviews, TabHasReviews bool

	Admin bool // each review links to its moderation page
	// WeekTop is "Destaques da semana" (desktop only, SPEC §11.3): the best
	// dishes of the week of the day shown. TopOn is false
	// without statistics.
	TopOn      bool
	WeekTop    []weekTopRow
	MinRatings int
}

// weekDay is a button of the day row on desktop.
type weekDay struct {
	Abbr    string // "seg"
	Num     int    // day of the month
	Name    string // "segunda-feira, 14 de dezembro", for screen readers
	Date    string // YYYY-MM-DD
	Current bool   // the day shown
}

// weekDays returns Monday to Friday of the week of t (a local date), plus t
// itself when it falls on a weekend, in order.
func weekDays(t time.Time) []weekDay {
	// Days since Monday: Sunday counts as the end of the week.
	offset := (int(t.Weekday()) + 6) % 7
	monday := t.AddDate(0, 0, -offset)
	var days []weekDay
	for i := range 7 {
		d := monday.AddDate(0, 0, i)
		if i >= 5 && i != offset {
			continue
		}
		days = append(days, weekDay{
			Abbr:    weekdaysAbbr[d.Weekday()],
			Num:     d.Day(),
			Name:    weekdaysPT[d.Weekday()] + ", " + longDate(d),
			Date:    d.Format(meals.DateLayout),
			Current: i == offset,
		})
	}
	return days
}

// weekTopRow is a dish of "Destaques da semana".
type weekTopRow struct {
	Name, URL, Score string
	Pct              int // bar width: the average out of 5 stars, in steps of 10
}

// weekTopShown is how many dishes "Destaques da semana" lists.
const weekTopShown = 5

// handleToday shows a day (?dia=YYYY-MM-DD, default today) with the meal in
// ?refeicao= selected (default: Day.Current).
func (s *Server) handleToday(w http.ResponseWriter, r *http.Request) {
	now := s.clock.Now()
	date := meals.Today(now)
	if d := r.URL.Query().Get("dia"); d != "" {
		if _, err := time.ParseInLocation(meals.DateLayout, d, meals.Location); err == nil {
			date = d
		}
	}
	day, err := s.today.Load(r.Context(), date, now, userFrom(r).ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	selected := day.Current
	if k := scraper.Kind(r.URL.Query().Get("refeicao")); k == scraper.Desjejum || k == scraper.Almoco || k == scraper.Jantar {
		selected = k
	}
	t, _ := time.ParseInLocation(meals.DateLayout, date, meals.Location)
	d := todayData{
		Day:       day,
		Selected:  selected,
		Weekday:   weekdaysPT[t.Weekday()],
		ShortDate: shortDate(t),
		LongDate:  longDate(t),
		Prev:      t.AddDate(0, 0, -1).Format(meals.DateLayout),
		Next:      t.AddDate(0, 0, 1).Format(meals.DateLayout),
		IsToday:   date == meals.Today(now),
		Admin:     isAdmin(r),
		Week:      weekDays(t),
	}
	for _, m := range day.Meals {
		if len(m.Reviews) > 0 {
			d.HasReviews = true
			d.TabHasReviews = d.TabHasReviews || m.Kind == selected
		}
	}
	if s.stats != nil {
		// Future meals have no reviews (they open at the meal), so the week
		// of a later day just stops at what exists.
		until := date
		top, err := s.stats.WeekTop(r.Context(), until, weekTopShown)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		d.TopOn, d.MinRatings = true, stats.MinRatings
		for _, w := range top {
			d.WeekTop = append(d.WeekTop, weekTopRow{
				Name: w.Name, URL: dishURL(w.DishID, w.Component), Score: formatAvgStars(w.X2()),
				Pct: int(math.Round(w.X2())) * 10,
			})
		}
	}
	p := s.pageFor(r, "Hoje", "hoje")
	p.Data = d
	s.page(w, r, http.StatusOK, "today", p)
}

// longDate formats a local date as "30 de novembro".
func longDate(t time.Time) string {
	return strconv.Itoa(t.Day()) + " de " + monthsLong[t.Month()-1]
}

// hhmm formats an instant as "11:20" in America/Sao_Paulo.
func hhmm(t time.Time) string { return t.In(meals.Location).Format("15:04") }

// isAdmin tells whether the signed-in user is an admin.
func isAdmin(r *http.Request) bool {
	u := userFrom(r)
	return u != nil && u.Role == accounts.RoleAdmin
}
