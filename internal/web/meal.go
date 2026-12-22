package web

import (
	"cmp"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/scraper"
	"github.com/shoui000/ruboxd/internal/today"
)

// mealData is what the meal page shows: the menu, the average and every
// review of one meal, a page at a time (SPEC §4, R6).
type mealData struct {
	Page         today.MealPage
	Weekday      string // "segunda-feira"
	LongDate     string // "30 de novembro"
	Back         string // the meal on the Today page
	Newer, Older string // links to the neighbour pages; empty at the ends
	Admin        bool   // each review links to its moderation page
	EditHref     string // the admin's menu editor for this meal
}

// maxMealPage is the last page number the meal page accepts: 3 million
// reviews of one meal is far more than the RU serves.
const maxMealPage = 100000

// handleMeal shows meal {id} with page ?pagina= (from 1) of its reviews.
func (s *Server) handleMeal(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.handleNotFound(w, r)
		return
	}
	page := 1
	if p := r.URL.Query().Get("pagina"); p != "" {
		// The cap keeps (page-1)*ReviewsPerPage far from overflowing.
		if page, err = strconv.Atoi(p); err != nil || page < 1 || page > maxMealPage {
			s.handleNotFound(w, r)
			return
		}
	}
	mp, err := s.today.LoadMeal(r.Context(), id, page, s.clock.Now(), userFrom(r).ID)
	if errors.Is(err, today.ErrMealNotFound) {
		s.handleNotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	t, _ := time.ParseInLocation(meals.DateLayout, mp.Date, meals.Location)
	d := mealData{
		Page:     mp,
		Weekday:  weekdaysPT[t.Weekday()],
		LongDate: longDate(t),
		Back:     "/?" + url.Values{"dia": {mp.Date}, "refeicao": {string(mp.Meal.Kind)}}.Encode(),
		Admin:    isAdmin(r),
	}
	if d.Admin && s.menus != nil {
		d.EditHref = "/admin/cardapio?" + url.Values{"dia": {mp.Date}, "refeicao": {string(mp.Meal.Kind)}}.Encode()
	}
	if page > 1 {
		d.Newer = mealURL(id, page-1)
	}
	if mp.More {
		d.Older = mealURL(id, page+1)
	}
	p := s.pageFor(r, mp.Meal.Label+" de "+d.LongDate, "hoje")
	p.Data = d
	s.page(w, r, http.StatusOK, "meal", p)
}

// mealURL is the address of page (from 1) of a meal page.
func mealURL(mealID int64, page int) string {
	u := "/refeicoes/" + strconv.FormatInt(mealID, 10)
	if page > 1 {
		u += "?pagina=" + strconv.Itoa(page)
	}
	return u
}

// reviewListData is what the "review-list" partial needs. Page is the page
// of the meal page the list is on, or 0 on the Today page: a like goes back
// to where it was made.
type reviewListData struct {
	Reviews []listedReview
	Admin   bool
	CSRF    string
	Page    int
}

// listedReview is a review with the meal it is about.
type listedReview struct {
	today.ReviewItem
	Kind scraper.Kind
	// Meal ("almoço") labels the review on desktop, in the Today list that
	// mixes the three meals; empty on the page of a single meal.
	Meal string
	// OffTab hides the review on phones: it is of a meal whose tab is not
	// the selected one.
	OffTab bool
}

// reviewList is the list of one meal (the meal page).
func reviewList(rs []today.ReviewItem, kind scraper.Kind, admin bool, csrf string, page int) reviewListData {
	l := reviewListData{Admin: admin, CSRF: csrf, Page: page}
	for _, rv := range rs {
		l.Reviews = append(l.Reviews, listedReview{ReviewItem: rv, Kind: kind})
	}
	return l
}

// dayReviewList is the list of the Today page: the reviews of every meal of
// the day, newest first. Phones only show those of the selected meal.
func dayReviewList(ms []today.Meal, selected scraper.Kind, admin bool, csrf string) reviewListData {
	l := reviewListData{Admin: admin, CSRF: csrf}
	for _, m := range ms {
		for _, rv := range m.Reviews {
			l.Reviews = append(l.Reviews, listedReview{
				ReviewItem: rv, Kind: m.Kind, Meal: strings.ToLower(m.Label), OffTab: m.Kind != selected,
			})
		}
	}
	// The order of each meal's list (ListMealReviews).
	slices.SortFunc(l.Reviews, func(a, b listedReview) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(b.ID, a.ID))
	})
	return l
}
