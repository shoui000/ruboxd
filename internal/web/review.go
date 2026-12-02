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
	// Photos of the saved review (SPEC §6), when PhotosOn.
	PhotosOn   bool
	Photos     []photoThumb
	PhotoError string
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
	d, err := s.reviewFormFor(r, meal, versions, r.URL.Query().Get("versao"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.reviewPage(w, r, http.StatusOK, d)
}

// reviewFormFor builds the form with the user's saved review and its photos.
func (s *Server) reviewFormFor(r *http.Request, meal reviews.Meal, versions []reviews.Version, wanted string) (reviewFormData, error) {
	mine, err := s.reviews.Mine(r.Context(), userFrom(r).ID, meal.ID)
	if err != nil {
		return reviewFormData{}, err
	}
	d := s.reviewForm(meal, versions, mine, wanted)
	if err := s.addPhotos(r, &d, mine); err != nil {
		return reviewFormData{}, err
	}
	return d, nil
}

// addPhotos fills the photo section of the form for the saved review.
func (s *Server) addPhotos(r *http.Request, d *reviewFormData, mine *reviews.Review) error {
	d.PhotosOn = s.files != nil
	if !d.PhotosOn || mine == nil {
		return nil
	}
	ps, err := s.reviews.Photos(r.Context(), mine.ID)
	if err != nil {
		return err
	}
	for _, p := range ps {
		d.Photos = append(d.Photos, photoThumb{ID: p.ID, Key: p.Key, ThumbKey: p.ThumbKey})
	}
	return nil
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

// Messages of the review form (SPEC §4).
const (
	msgReviewNoRating    = "Escolha a nota geral, de meia a cinco estrelas."
	msgReviewComment     = "O comentário pode ter até 2000 caracteres."
	msgReviewMenuChanged = "O cardápio mudou enquanto você avaliava. Confira as notas e envie de novo."
)

// handleSaveReview saves the user's review and goes back to the Today page.
func (s *Server) handleSaveReview(w http.ResponseWriter, r *http.Request) {
	meal, versions, ok := s.reviewMeal(w, r)
	if !ok {
		return
	}
	versionID := r.PostFormValue("versao")
	d := s.reviewForm(meal, versions, nil, versionID)
	in := reviews.Input{
		VersionID: d.VersionID,
		RatingX2:  formRating(r.PostFormValue("nota")),
		Comment:   r.PostFormValue("comentario"),
	}
	if versionID != strconv.FormatInt(d.VersionID, 10) {
		in.VersionID = -1 // a version the meal does not have: rejected below
	}
	var selected reviews.Version
	for _, v := range versions {
		if v.ID == d.VersionID {
			selected = v
		}
	}
	for i, it := range selected.Items {
		v := formRating(r.PostFormValue(dishFieldName(it.Component, it.DishID)))
		in.Dishes = append(in.Dishes, reviews.DishRating{Component: it.Component, DishID: it.DishID, RatingX2: v})
		d.Dishes[i].Input.Value = v
	}

	user := userFrom(r)
	_, err := s.reviews.Save(r.Context(), user.ID, meal.ID, in)
	if err != nil {
		mine, mineErr := s.reviews.Mine(r.Context(), user.ID, meal.ID)
		if mineErr != nil {
			s.serverError(w, r, mineErr)
			return
		}
		d.Editing = mine != nil
		if err := s.addPhotos(r, &d, mine); err != nil {
			s.serverError(w, r, err)
			return
		}
		d.Overall.Value = in.RatingX2
		d.Comment = in.Comment
		switch {
		case errors.Is(err, reviews.ErrRating):
			d.Error = msgReviewNoRating
		case errors.Is(err, reviews.ErrCommentTooLong):
			d.Error = msgReviewComment
		case errors.Is(err, reviews.ErrWrongVersion), errors.Is(err, reviews.ErrDishNotInMenu), errors.Is(err, reviews.ErrNoMenu):
			d.Error = msgReviewMenuChanged
		case errors.Is(err, reviews.ErrNotOpen):
			http.Redirect(w, r, todayHref(meal), http.StatusSeeOther)
			return
		default:
			s.serverError(w, r, err)
			return
		}
		s.reviewPage(w, r, http.StatusUnprocessableEntity, d)
		return
	}
	s.log.InfoContext(r.Context(), "review saved", "user_id", user.ID, "meal_id", meal.ID)
	http.Redirect(w, r, todayHref(meal), http.StatusSeeOther)
}

// formRating reads a star input: "" (Sem nota) or a number from 1 to 10.
// Anything else is 0, which Save turns into "no rating" (dishes) or an
// error (overall).
func formRating(v string) int {
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0
	}
	if n < 1 || n > 10 {
		return -1 // out of range: Save rejects it
	}
	return n
}
