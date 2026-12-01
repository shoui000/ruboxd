package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/reviews"
	"github.com/shoui000/ruboxd/internal/today"
)

var weekdaysShort = [...]string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"}

// versionChoice is one card of "Qual cardápio você comeu?" (mockup B-avaliar).
type versionChoice struct {
	Title, Detail, Href string
	Selected            bool
}

type dishField struct {
	Label, Name string
	Input       StarInput
}

type reviewFormData struct {
	MealID    int64
	Back      string // the Today page of this meal
	Kicker    string // "almoço · ter, 1 dez."
	Versions  []versionChoice
	VersionID int64
	Overall   StarInput
	Dishes    []dishField
	Comment   string
	Editing   bool
	Error     string
}

// dishFieldName is the form field of a dish's quick rating.
func dishFieldName(component string, dishID int64) string {
	return "prato-" + component + "-" + strconv.FormatInt(dishID, 10)
}

// reviewMeal loads the meal of /avaliar/{id} and answers the cases where no
// form can be shown. ok is false when the response was already written.
func (s *Server) reviewMeal(w http.ResponseWriter, r *http.Request) (reviews.Meal, []reviews.Version, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.handleNotFound(w, r)
		return reviews.Meal{}, nil, false
	}
	meal, err := s.reviews.Meal(r.Context(), id)
	if errors.Is(err, reviews.ErrMealNotFound) {
		s.handleNotFound(w, r)
		return reviews.Meal{}, nil, false
	}
	if err != nil {
		s.serverError(w, r, err)
		return reviews.Meal{}, nil, false
	}
	open, err := s.reviews.Open(meal)
	if err != nil {
		s.serverError(w, r, err)
		return reviews.Meal{}, nil, false
	}
	versions, err := s.reviews.Versions(r.Context(), meal.ID)
	if err != nil {
		s.serverError(w, r, err)
		return reviews.Meal{}, nil, false
	}
	if !open || len(versions) == 0 {
		// The Today page explains why ("abre às", no menu yet).
		http.Redirect(w, r, todayHref(meal), http.StatusSeeOther)
		return reviews.Meal{}, nil, false
	}
	return meal, versions, true
}

func todayHref(m reviews.Meal) string {
	return "/?dia=" + m.Date + "&refeicao=" + string(m.Kind)
}

// handleReviewForm shows the review form, filled with the user's review if
// there is one. ?versao= picks the menu version whose dishes are listed.
func (s *Server) handleReviewForm(w http.ResponseWriter, r *http.Request) {
	meal, versions, ok := s.reviewMeal(w, r)
	if !ok {
		return
	}
	mine, err := s.reviews.Mine(r.Context(), userFrom(r).ID, meal.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := s.reviewForm(meal, versions, mine, r.URL.Query().Get("versao"))
	s.reviewPage(w, r, http.StatusOK, d)
}

// reviewForm builds the form. The selected version is ?versao= when it is
// one of the meal's, else the one of the saved review, else the current.
func (s *Server) reviewForm(meal reviews.Meal, versions []reviews.Version, mine *reviews.Review, wanted string) reviewFormData {
	selected := versions[0] // newest
	for _, v := range versions {
		if v.Current {
			selected = v
		}
	}
	if mine != nil {
		for _, v := range versions {
			if v.ID == mine.VersionID {
				selected = v
			}
		}
	}
	for _, v := range versions {
		if strconv.FormatInt(v.ID, 10) == wanted {
			selected = v
		}
	}

	t, _ := time.ParseInLocation(meals.DateLayout, meal.Date, meals.Location)
	d := reviewFormData{
		MealID:    meal.ID,
		Back:      todayHref(meal),
		Kicker:    fmt.Sprintf("%s · %s, %s", strings.ToLower(today.KindLabel(meal.Kind)), weekdaysShort[t.Weekday()], shortDate(t)),
		VersionID: selected.ID,
		Overall:   StarInput{Name: "nota", Legend: "Nota geral", Required: true},
		Editing:   mine != nil,
	}
	if len(versions) > 1 {
		for _, v := range versions {
			c := versionChoice{
				Title:    fmt.Sprintf("Versão %d", v.No),
				Href:     fmt.Sprintf("/avaliar/%d?versao=%d", meal.ID, v.ID),
				Selected: v.ID == selected.ID,
			}
			if v.Current {
				c.Title += " · atual"
			}
			verb := "publicada"
			if v.No > 1 {
				verb = "alterada"
			}
			c.Detail = verb + " às " + hhmm(v.CreatedAt)
			if len(v.Items) > 0 {
				c.Detail += " · " + v.Items[0].Name
			}
			d.Versions = append(d.Versions, c)
		}
	}
	rated := map[string]int{}
	if mine != nil {
		d.Overall.Value = mine.RatingX2
		d.Comment = mine.Comment
		if mine.VersionID == selected.ID {
			for _, dr := range mine.Dishes {
				rated[dishFieldName(dr.Component, dr.DishID)] = dr.RatingX2
			}
		}
	}
	for _, it := range selected.Items {
		name := dishFieldName(it.Component, it.DishID)
		label := today.ComponentLabel(it.Component, it.SectionTitle)
		d.Dishes = append(d.Dishes, dishField{
			Label: label, Name: it.Name,
			Input: StarInput{Name: name, Legend: label + ": " + it.Name, Value: rated[name], Small: true, Clearable: true},
		})
	}
	return d
}

func (s *Server) reviewPage(w http.ResponseWriter, r *http.Request, status int, d reviewFormData) {
	p := s.pageFor(r, "Avaliar", "hoje")
	p.Data = d
	s.page(w, r, status, "review", p)
}
