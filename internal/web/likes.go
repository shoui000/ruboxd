package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/shoui000/ruboxd/internal/reviews"
)

// handleLike likes a review, or takes the like back, and goes back to the
// review: on page ?pagina= of the meal page when the form came from there,
// else on the Today page of its meal (SPEC §4). It works without
// JavaScript; the anchor keeps the screen where it was.
func (s *Server) handleLike(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.handleNotFound(w, r)
		return
	}
	ctx := r.Context()
	_, err = s.reviews.ToggleLike(ctx, userFrom(r).ID, id)
	switch {
	case errors.Is(err, reviews.ErrReviewNotFound):
		s.handleNotFound(w, r)
		return
	case errors.Is(err, reviews.ErrOwnReview):
		s.page(w, r, http.StatusForbidden, "forbidden", s.pageFor(r, "Acesso negado", ""))
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	rv, err := s.reviews.ForModeration(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	back := "/?" + url.Values{"dia": {rv.Date}, "refeicao": {string(rv.Kind)}}.Encode()
	if page, err := strconv.Atoi(r.PostFormValue("pagina")); err == nil && page >= 1 && page <= maxMealPage {
		back = mealURL(rv.MealID, page)
	}
	back += "#avaliacao-" + strconv.FormatInt(id, 10)
	http.Redirect(w, r, back, http.StatusSeeOther)
}
