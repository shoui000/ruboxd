package web

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/reviews"
	"github.com/shoui000/ruboxd/internal/today"
)

// moderateData is the admin's page to delete a review's comment or the
// whole review (SPEC §2).
type moderateData struct {
	ID       int64
	Author   string
	Meal     string // "Almoço de 1 dez."
	RatingX2 int
	Comment  string
	Back     string // the Today page of the meal
	Photos   []photoThumb
	Reason   string
	Error    string
}

// photo returns the photo id in acao ("foto:<id>") when it is one of the
// review's photos.
func (d moderateData) photo(acao string) (int64, bool) {
	raw, ok := strings.CutPrefix(acao, "foto:")
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	for _, p := range d.Photos {
		if p.ID == id {
			return id, true
		}
	}
	return 0, false
}

// moderateTarget reads the review in /admin/avaliacoes/{id}, or answers 404.
func (s *Server) moderateTarget(w http.ResponseWriter, r *http.Request) (moderateData, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.handleNotFound(w, r)
		return moderateData{}, false
	}
	rv, err := s.reviews.ForModeration(r.Context(), id)
	if errors.Is(err, reviews.ErrReviewNotFound) {
		s.handleNotFound(w, r)
		return moderateData{}, false
	}
	if err != nil {
		s.serverError(w, r, err)
		return moderateData{}, false
	}
	t, err := time.ParseInLocation(meals.DateLayout, rv.Date, meals.Location)
	if err != nil {
		s.serverError(w, r, fmt.Errorf("review %d: meal date %q: %w", id, rv.Date, err))
		return moderateData{}, false
	}
	d := moderateData{
		ID: rv.ID, Author: rv.Author, RatingX2: rv.RatingX2, Comment: rv.Comment,
		Meal: today.KindLabel(rv.Kind) + " de " + shortDate(t),
		Back: "/?" + url.Values{"dia": {rv.Date}, "refeicao": {string(rv.Kind)}}.Encode(),
	}
	ps, err := s.reviews.Photos(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return moderateData{}, false
	}
	for _, p := range ps {
		d.Photos = append(d.Photos, photoThumb{ID: p.ID, Key: p.Key, ThumbKey: p.ThumbKey})
	}
	return d, true
}

func (s *Server) handleModeratePage(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.moderateTarget(w, r); ok {
		s.moderatePage(w, r, http.StatusOK, d)
	}
}

func (s *Server) moderatePage(w http.ResponseWriter, r *http.Request, status int, d moderateData) {
	p := s.pageFor(r, "Moderar avaliação", "")
	p.Data = d
	s.page(w, r, status, "admin_moderate", p)
}

// handleModerate deletes the comment (acao=comentario) or the whole review
// (acao=avaliacao) and goes back to the meal on the Today page.
func (s *Server) handleModerate(w http.ResponseWriter, r *http.Request) {
	d, ok := s.moderateTarget(w, r)
	if !ok {
		return
	}
	d.Reason = r.PostFormValue("motivo")
	ctx := r.Context()
	admin := userFrom(r)
	var err error
	var done string
	next := d.Back // after the review or its comment, the meal
	switch r.PostFormValue("acao") {
	case "comentario":
		var changed bool
		changed, err = s.reviews.DeleteComment(ctx, *admin, d.ID, d.Reason)
		if changed {
			done = "review comment deleted"
		}
	case "avaliacao":
		err = s.reviews.Delete(ctx, *admin, d.ID, d.Reason)
		done = "review deleted"
	default:
		// acao=foto:<id> deletes one photo of this review and stays here.
		photoID, ok := d.photo(r.PostFormValue("acao"))
		if !ok {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		err = s.reviews.DeletePhoto(ctx, *admin, photoID, d.Reason)
		done = "review photo deleted"
		next = "/admin/avaliacoes/" + strconv.FormatInt(d.ID, 10)
	}
	if errors.Is(err, reviews.ErrFilesLeft) {
		// Done in the database; only the photo files stayed on disk.
		s.log.WarnContext(ctx, "photo files left after moderation", slog.Int64("review_id", d.ID), slog.Any("error", err))
		err = nil
	}
	switch {
	case errors.Is(err, reviews.ErrReason):
		d.Error = fmt.Sprintf("Escreva o motivo, com até %d caracteres.", reviews.MaxModerationReason)
		s.moderatePage(w, r, http.StatusUnprocessableEntity, d)
		return
	case errors.Is(err, reviews.ErrReviewNotFound):
		s.handleNotFound(w, r)
		return
	case errors.Is(err, accounts.ErrForbidden):
		s.page(w, r, http.StatusForbidden, "forbidden", s.pageFor(r, "Acesso negado", ""))
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	if done != "" {
		s.log.InfoContext(ctx, done, slog.Int64("admin_id", admin.ID), slog.Int64("review_id", d.ID))
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}
