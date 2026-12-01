package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/auth"
)

// resetProblem is the page shown instead of the form when the link cannot
// be used.
var (
	resetInvalid = inviteProblem{"Este link não existe", "Confira se você copiou o link inteiro.", http.StatusNotFound}
	resetExpired = inviteProblem{"Este link expirou", "O link de redefinição vale por 24 horas.", http.StatusGone}
	resetUsed    = inviteProblem{"Este link já foi usado", "Cada link troca a senha uma vez só.", http.StatusGone}
	resetBanned  = inviteProblem{"Esta conta está bloqueada", "Não é possível trocar a senha de uma conta bloqueada.", http.StatusForbidden}
)

func resetProblemFor(err error) (p inviteProblem, ok bool) {
	switch {
	case errors.Is(err, accounts.ErrResetInvalid):
		return resetInvalid, true
	case errors.Is(err, accounts.ErrResetExpired):
		return resetExpired, true
	case errors.Is(err, accounts.ErrResetUsed):
		return resetUsed, true
	case errors.Is(err, accounts.ErrBanned):
		return resetBanned, true
	}
	return inviteProblem{}, false
}

type resetData struct {
	Problem  *inviteProblem
	Token    string
	Username string
	Done     bool

	FormError, PasswordError, ConfirmError string
}

func (s *Server) resetPage(w http.ResponseWriter, r *http.Request, status int, d resetData) {
	tok, err := s.csrfToken(r)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.page(w, r, status, "reset", Page{Title: "Nova senha", Plain: true, CSRF: tok, Data: d})
}

// handleResetPage checks the link in ?token= before showing the form.
func (s *Server) handleResetPage(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	check, err := s.accounts.CheckPasswordReset(r.Context(), token)
	if p, ok := resetProblemFor(err); ok {
		s.resetPage(w, r, p.Status, resetData{Problem: &p})
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.resetPage(w, r, http.StatusOK, resetData{Token: token, Username: check.Username})
}

// handleReset sets the new password and ends every open session of the
// user: a reset often means someone else may know the old password. Each
// attempt counts in the sign-up limit per IP.
func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token := r.PostFormValue("token")
	password := r.PostFormValue("password")
	ipKey := "ip:" + s.clientIP(r)

	check, err := s.accounts.CheckPasswordReset(ctx, token)
	if p, ok := resetProblemFor(err); ok {
		s.resetPage(w, r, p.Status, resetData{Problem: &p})
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := resetData{Token: token, Username: check.Username}
	if blocked(s.signupPerIP, ipKey) {
		d.FormError = msgSignupTooMany
		s.resetPage(w, r, http.StatusTooManyRequests, d)
		return
	}
	fail(s.signupPerIP, ipKey)
	if password != r.PostFormValue("password_confirm") {
		d.ConfirmError = msgConfirmMismatch
		s.resetPage(w, r, http.StatusUnprocessableEntity, d)
		return
	}
	reset, err := s.accounts.ResetPassword(ctx, token, password)
	if p, ok := resetProblemFor(err); ok { // used, expired or banned meanwhile
		s.resetPage(w, r, p.Status, resetData{Problem: &p})
		return
	}
	switch {
	case errors.Is(err, auth.ErrPasswordShort):
		d.PasswordError = msgPasswordShort
	case errors.Is(err, auth.ErrPasswordLong):
		d.PasswordError = msgPasswordLong
	case errors.Is(err, auth.ErrPasswordInvalid):
		d.PasswordError = msgPasswordInvalid
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	if err != nil {
		s.resetPage(w, r, http.StatusUnprocessableEntity, d)
		return
	}
	ended, err := s.endSessionsOf(ctx, reset.UserID)
	if err != nil {
		// The password already changed and the link is spent, so the page
		// still says so. Old sessions may stay open until they expire: the
		// error log is how an admin finds out.
		s.log.ErrorContext(ctx, "end sessions after password reset", slog.Int64("user_id", reset.UserID), slog.Any("error", err))
	}
	s.log.InfoContext(ctx, "password reset", slog.Int64("user_id", reset.UserID), slog.Int("sessions_ended", ended))
	s.resetPage(w, r, http.StatusOK, resetData{Done: true, Username: reset.Username})
}

// endSessionsOf destroys every session signed in as userID.
func (s *Server) endSessionsOf(ctx context.Context, userID int64) (int, error) {
	n := 0
	err := s.sessions.Iterate(ctx, func(ctx context.Context) error {
		if s.sessions.GetInt64(ctx, sessionUserKey) != userID {
			return nil
		}
		n++
		return s.sessions.Destroy(ctx)
	})
	return n, err
}
