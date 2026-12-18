package web

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/photos"
	"github.com/shoui000/ruboxd/internal/reviews"
	"github.com/shoui000/ruboxd/internal/storage"
)

// photoSlots is how many uploads are decoded at the same time. A 40 MP
// 16-bit PNG takes about 320 MB to decode, so a few at once could exhaust a
// small server (#71); the others wait their turn.
const photoSlots = 2

// Messages of the photo section of the review page (SPEC §6).
const (
	msgPhotoMissing   = "Escolha uma foto."
	msgPhotoTooLarge  = "A foto pode ter até 8 MB."
	msgPhotoTooBig    = "A foto pode ter até 40 megapixels."
	msgPhotoFormat    = "Envie uma foto JPEG, PNG ou WebP."
	msgPhotoCorrupted = "Não deu para ler essa imagem. Tente outra."
	msgPhotoNoReview  = "Envie a avaliação antes de pôr fotos."
	msgPhotoLimit     = "Cada avaliação tem até 3 fotos."
	msgPhotoDaily     = "Você já enviou 30 fotos hoje. Tente de novo amanhã."
)

// photoThumb is a photo on the review page.
type photoThumb struct {
	ID            int64
	Key, ThumbKey string
}

// processPhoto decodes an upload when a slot is free (#71). It returns the
// context's error when the request ends while waiting.
func (s *Server) processPhoto(ctx context.Context, r io.Reader) (photos.Result, error) {
	select {
	case s.photoSlots <- struct{}{}:
	case <-ctx.Done():
		return photos.Result{}, ctx.Err()
	}
	defer func() { <-s.photoSlots }()
	return photos.Process(r)
}

// handleAddPhoto adds one photo to the user's review of the meal and goes
// back to the review page.
func (s *Server) handleAddPhoto(w http.ResponseWriter, r *http.Request) {
	meal, versions, ok := s.reviewMeal(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	user := userFrom(r)
	msg := ""
	// The CSRF check bounded the body and, when the token came in the form,
	// already parsed it; with the token in the header, parse it here, in
	// memory and with the same limit.
	if parseBody(r, maxUploadBody) {
		s.tooLarge(w, r, maxUploadBody, true)
		return
	}
	f, _, err := r.FormFile("foto")
	if err != nil {
		msg = msgPhotoMissing
	} else {
		defer f.Close()
		var res photos.Result
		res, err = s.processPhoto(ctx, f)
		if err == nil {
			var p reviews.Photo
			p, err = s.reviews.AddPhoto(ctx, user.ID, meal.ID, res)
			if err == nil {
				s.log.InfoContext(ctx, "photo added", slog.Int64("user_id", user.ID), slog.Int64("meal_id", meal.ID), slog.Int64("photo_id", p.ID))
			}
		}
		switch {
		case err == nil:
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return // nobody is waiting for the answer
		case errors.Is(err, photos.ErrTooLarge):
			msg = msgPhotoTooLarge
		case errors.Is(err, photos.ErrTooBig):
			msg = msgPhotoTooBig
		case errors.Is(err, photos.ErrFormat):
			msg = msgPhotoFormat
		case errors.Is(err, photos.ErrCorrupted):
			msg = msgPhotoCorrupted
		case errors.Is(err, reviews.ErrNoReview):
			msg = msgPhotoNoReview
		case errors.Is(err, reviews.ErrPhotoLimit):
			msg = msgPhotoLimit
		case errors.Is(err, reviews.ErrDailyLimit):
			msg = msgPhotoDaily
		default:
			s.serverError(w, r, err)
			return
		}
	}
	if msg == "" {
		http.Redirect(w, r, "/avaliar/"+strconv.FormatInt(meal.ID, 10)+"#fotos", http.StatusSeeOther)
		return
	}
	d, err := s.reviewFormFor(r, meal, versions, "", "")
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d.PhotoError = msg
	s.reviewPage(w, r, http.StatusUnprocessableEntity, d)
}

// handleDeletePhoto removes one of the user's photos and goes back to the
// review page of the meal in the form.
func (s *Server) handleDeletePhoto(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.handleNotFound(w, r)
		return
	}
	ctx := r.Context()
	user := userFrom(r)
	// No reason: only the author passes. An admin moderates elsewhere.
	err = s.reviews.DeletePhoto(ctx, *user, id, "")
	if errors.Is(err, reviews.ErrFilesLeft) {
		s.log.WarnContext(ctx, "photo files left", slog.Int64("photo_id", id), slog.Any("error", err))
		err = nil
	}
	switch {
	case errors.Is(err, reviews.ErrPhotoNotFound):
		s.handleNotFound(w, r)
		return
	case errors.Is(err, accounts.ErrForbidden), errors.Is(err, reviews.ErrReason):
		s.page(w, r, http.StatusForbidden, "forbidden", s.pageFor(r, "Acesso negado", ""))
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	s.log.InfoContext(ctx, "photo deleted", slog.Int64("user_id", user.ID), slog.Int64("photo_id", id))
	back := "/"
	if meal, err := strconv.ParseInt(r.PostFormValue("refeicao"), 10, 64); err == nil {
		back = "/avaliar/" + strconv.FormatInt(meal, 10) + "#fotos"
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// handlePhoto serves a stored photo or thumbnail to signed-in users only
// (the gate), as a JPEG that the browser must not sniff (SPEC §6). Keys
// never repeat, so the file can stay in the browser's private cache.
func (s *Server) handlePhoto(w http.ResponseWriter, r *http.Request) {
	rc, err := s.files.Open(r.Context(), r.PathValue("key"))
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalidKey) {
		s.handleNotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	defer rc.Close()
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	if _, err := io.Copy(w, rc); err != nil {
		s.log.WarnContext(r.Context(), "serve photo", slog.Any("error", err))
	}
}
