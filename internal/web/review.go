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
	"github.com/shoui000/ruboxd/internal/scraper"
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
	// Companions (SPEC §4): the tagged usernames (checked chips), what was
	// typed in "+ marcar pessoa" and the people without an account.
	CompanionsLabel string // "Almoçou com"
	Companions      []string
	CompanionsNew   string
	Extra           int
	Taggable        []string // suggestions, without the user
	// "Comeu algo diferente" (SPEC §4, §11): Different shows one field per
	// dish of the chosen version, filled with the menu, instead of the dish
	// ratings; the review goes pending. The links switch the mode.
	Different     bool
	DifferentHref string
	CancelHref    string
	Report        []reportRow
	// Photos of the saved review (SPEC §6), when PhotosOn.
	PhotosOn   bool
	Photos     []photoThumb
	PhotoError string
}

// reportRow is one dish of "comeu algo diferente": what was served in a
// component, with its dish-by-dish rating.
type reportRow struct {
	Index     int
	Component string
	Label     string
	Text      string
	Input     StarInput
}

// reportField is the form field of row i of the report.
func reportField(i int, part string) string { return "relato-" + strconv.Itoa(i) + "-" + part }

// reportRows fills the report: the saved one when it is for this version,
// else the dishes of the version (the author changes only what differs).
func reportRows(selected reviews.Version, mine *reviews.Review) []reportRow {
	var items []reviews.ServedItem
	if mine != nil && mine.VersionID == selected.ID && len(mine.Served) > 0 {
		items = mine.Served
	} else {
		for _, it := range selected.Items {
			if scraper.IsComponent(it.Component) {
				items = append(items, reviews.ServedItem{Component: it.Component, Text: it.Name})
			}
		}
	}
	rows := make([]reportRow, 0, len(items))
	for i, it := range items {
		rows = append(rows, reportRowFor(i, it))
	}
	return rows
}

func reportRowFor(i int, it reviews.ServedItem) reportRow {
	label := today.ComponentLabel(it.Component, "")
	return reportRow{
		Index: i, Component: it.Component, Label: label, Text: it.Text,
		Input: StarInput{Name: reportField(i, "nota"), Legend: "Nota de " + label, Value: it.RatingX2, Small: true, Clearable: true},
	}
}

// formReport reads the report rows of the form, at most MaxServed+1 (one
// more makes Save refuse a form that sends too many).
func formReport(r *http.Request) []reviews.ServedItem {
	var out []reviews.ServedItem
	for i := 0; i <= reviews.MaxServed; i++ {
		c, ok := r.PostForm[reportField(i, "componente")]
		if !ok {
			break
		}
		out = append(out, reviews.ServedItem{
			Component: c[0], Text: r.PostFormValue(reportField(i, "texto")),
			RatingX2: formRating(r.PostFormValue(reportField(i, "nota"))),
		})
	}
	return out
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
	d, err := s.reviewFormFor(r, meal, versions, r.URL.Query().Get("versao"), r.URL.Query().Get("diferente"))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.reviewPage(w, r, http.StatusOK, d)
}

// reviewFormFor builds the form with the user's saved review and its photos.
func (s *Server) reviewFormFor(r *http.Request, meal reviews.Meal, versions []reviews.Version, wanted, different string) (reviewFormData, error) {
	mine, err := s.reviews.Mine(r.Context(), userFrom(r).ID, meal.ID)
	if err != nil {
		return reviewFormData{}, err
	}
	d := s.reviewForm(meal, versions, mine, wanted, different)
	if err := s.addPhotos(r, &d, mine); err != nil {
		return reviewFormData{}, err
	}
	if err := s.addTaggable(r, &d); err != nil {
		return reviewFormData{}, err
	}
	return d, nil
}

// companionsLabels name the companion field after the meal (SPEC §4).
var companionsLabels = map[scraper.Kind]string{
	scraper.Desjejum: "Tomou café com",
	scraper.Almoco:   "Almoçou com",
	scraper.Jantar:   "Jantou com",
}

// addTaggable fills the suggestions of "+ marcar pessoa": everyone who can
// be tagged but the user and who is tagged already.
func (s *Server) addTaggable(r *http.Request, d *reviewFormData) error {
	names, err := s.reviews.TaggableUsernames(r.Context())
	if err != nil {
		return err
	}
	skip := map[string]bool{userFrom(r).Username: true}
	for _, c := range d.Companions {
		skip[c] = true
	}
	d.Taggable = d.Taggable[:0]
	for _, n := range names {
		if !skip[n] {
			d.Taggable = append(d.Taggable, n)
		}
	}
	return nil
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
// different is ?diferente=: "1" opens the report, "0" closes it, and
// empty opens it when the saved review has one.
func (s *Server) reviewForm(meal reviews.Meal, versions []reviews.Version, mine *reviews.Review, wanted, different string) reviewFormData {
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
		MealID:          meal.ID,
		Back:            todayHref(meal),
		Kicker:          fmt.Sprintf("%s · %s, %s", strings.ToLower(today.KindLabel(meal.Kind)), weekdaysShort[t.Weekday()], shortDate(t)),
		VersionID:       selected.ID,
		Overall:         StarInput{Name: "nota", Legend: "Nota geral", Required: true},
		Editing:         mine != nil,
		CompanionsLabel: companionsLabels[meal.Kind],
	}
	base := fmt.Sprintf("/avaliar/%d?versao=%d", meal.ID, selected.ID)
	d.DifferentHref, d.CancelHref = base+"&diferente=1", base+"&diferente=0"
	d.Different = different == "1" || (different == "" && mine != nil && len(mine.Served) > 0)
	if d.Different {
		d.Report = reportRows(selected, mine)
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
			if d.Different {
				c.Href += "&diferente=1" // switching versions keeps the report open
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
		d.Companions = mine.Companions
		d.Extra = mine.Extra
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
	msgReviewNoRating          = "Escolha a nota geral, de meia a cinco estrelas."
	msgReviewComment           = "O comentário pode ter até 2000 caracteres."
	msgReviewMenuChanged       = "O cardápio mudou enquanto você avaliava. Confira as notas e envie de novo."
	msgReviewTooManyCompanions = "Marque até 10 pessoas."
	msgReviewExtra             = "Pessoas sem conta: de 0 a 20."
	msgReviewServedEmpty       = "Diga o que foi servido em pelo menos um prato."
	msgReviewServed            = "Confira os pratos relatados: até 20, com até 200 caracteres cada."
)

// companionErrorPT explains which names cannot be tagged.
func companionErrorPT(ce *reviews.CompanionError) string {
	var parts []string
	if len(ce.Unknown) > 0 {
		parts = append(parts, "Não achamos "+listPT(ce.Unknown)+" entre as contas do site.")
	}
	for _, name := range ce.Declined {
		parts = append(parts, name+" disse que não estava nesta refeição.")
	}
	return strings.Join(parts, " ")
}

// listPT joins names as "a, b e c".
func listPT(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " e " + names[len(names)-1]
}

// formExtra reads the people-without-account field: empty is 0, anything
// that is not a number is -1, which Save refuses.
func formExtra(v string) int {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return -1
	}
	return n
}

// handleSaveReview saves the user's review and goes back to the Today page.
func (s *Server) handleSaveReview(w http.ResponseWriter, r *http.Request) {
	meal, versions, ok := s.reviewMeal(w, r)
	if !ok {
		return
	}
	versionID := r.PostFormValue("versao")
	different := r.PostFormValue("diferente") == "1"
	d := s.reviewForm(meal, versions, nil, versionID, "0")
	in := reviews.Input{
		VersionID:  d.VersionID,
		RatingX2:   formRating(r.PostFormValue("nota")),
		Comment:    r.PostFormValue("comentario"),
		Companions: append(r.PostForm["companhia"], r.PostFormValue("companhia_nova")),
		Extra:      formExtra(r.PostFormValue("sem_conta")),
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
	if different {
		in.Different, in.Served = true, formReport(r)
		d.Different = true
		for i, it := range in.Served {
			d.Report = append(d.Report, reportRowFor(i, it))
		}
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
		d.Companions = reviews.ParseCompanions(r.PostForm["companhia"]...)
		d.CompanionsNew = r.PostFormValue("companhia_nova")
		d.Extra = max(0, min(in.Extra, reviews.MaxExtra))
		if err := s.addTaggable(r, &d); err != nil {
			s.serverError(w, r, err)
			return
		}
		var ce *reviews.CompanionError
		switch {
		case errors.Is(err, reviews.ErrRating):
			d.Error = msgReviewNoRating
		case errors.Is(err, reviews.ErrCommentTooLong):
			d.Error = msgReviewComment
		case errors.Is(err, reviews.ErrWrongVersion), errors.Is(err, reviews.ErrDishNotInMenu), errors.Is(err, reviews.ErrNoMenu):
			d.Error = msgReviewMenuChanged
		case errors.As(err, &ce):
			d.Error = companionErrorPT(ce)
		case errors.Is(err, reviews.ErrTooManyCompanions):
			d.Error = msgReviewTooManyCompanions
		case errors.Is(err, reviews.ErrExtra):
			d.Error = msgReviewExtra
		case errors.Is(err, reviews.ErrServedEmpty):
			d.Error = msgReviewServedEmpty
		case errors.Is(err, reviews.ErrServed):
			d.Error = msgReviewServed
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
