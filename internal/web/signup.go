package web

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"time"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/auth"
)

// inviteProblem is the page shown instead of the form when the invite
// cannot be used (SPEC §2: checked before showing the form).
type inviteProblem struct {
	Title, Text string
	Status      int
}

var (
	problemInvalid = inviteProblem{"Este convite não existe", "Confira se você copiou o link inteiro.", http.StatusNotFound}
	problemExpired = inviteProblem{"Este convite expirou", "O convite passou do prazo de validade.", http.StatusGone}
	problemRevoked = inviteProblem{"Este convite foi cancelado", "Quem administra o site cancelou este convite.", http.StatusGone}
	problemUsed    = inviteProblem{"Este convite já foi usado", "Cada convite cria uma conta só, e este já foi usado.", http.StatusGone}
)

// inviteProblemFor maps CheckInvite's errors to their page; ok is false for
// any other error.
func inviteProblemFor(err error) (p inviteProblem, ok bool) {
	switch {
	case errors.Is(err, accounts.ErrInviteInvalid):
		return problemInvalid, true
	case errors.Is(err, accounts.ErrInviteExpired):
		return problemExpired, true
	case errors.Is(err, accounts.ErrInviteRevoked):
		return problemRevoked, true
	case errors.Is(err, accounts.ErrInviteUsed):
		return problemUsed, true
	}
	return inviteProblem{}, false
}

type signupData struct {
	Problem   *inviteProblem
	Token     string
	Inviter   string
	ExpiresIn string // "em 12 dias"
	Username  string

	FormError, UsernameError, PasswordError, ConfirmError string
}

// expiresIn says when an invite expires, in whole days ("em 12 dias").
func expiresIn(d time.Duration) string {
	days := int(math.Round(d.Hours() / 24))
	switch {
	case days < 1:
		return "em menos de um dia"
	case days == 1:
		return "em 1 dia"
	}
	return fmt.Sprintf("em %d dias", days)
}

// handleSignupPage checks the invite in ?convite= before showing anything.
func (s *Server) handleSignupPage(w http.ResponseWriter, r *http.Request) {
	if userFrom(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	token := r.URL.Query().Get("convite")
	check, err := s.accounts.CheckInvite(r.Context(), token)
	if p, ok := inviteProblemFor(err); ok {
		s.signupPage(w, r, p.Status, signupData{Problem: &p})
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.signupPage(w, r, http.StatusOK, signupData{
		Token: token, Inviter: check.Inviter, ExpiresIn: expiresIn(check.ExpiresAt.Sub(s.clock.Now())),
	})
}

func (s *Server) signupPage(w http.ResponseWriter, r *http.Request, status int, d signupData) {
	tok, err := s.csrfToken(r)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.page(w, r, status, "signup", Page{Title: "Criar conta", Plain: true, CSRF: tok, Data: d})
}

// Messages of the sign-up form (SPEC §2).
const (
	msgSignupTooMany   = "Muitas tentativas seguidas. Espere alguns minutos e tente de novo."
	msgUsernameTaken   = "Esse usuário já existe. Escolha outro."
	msgUsernameLength  = "Use de 3 a 20 caracteres."
	msgUsernameChars   = "Use só letras minúsculas, números, ponto e _."
	msgPasswordShort   = "A senha precisa ter pelo menos 10 caracteres."
	msgPasswordLong    = "A senha pode ter no máximo 72 bytes (72 letras sem acento)."
	msgPasswordInvalid = "A senha tem caracteres que não são texto."
	msgConfirmMismatch = "As senhas não são iguais."
)

// handleSignup creates the account and signs the new user in. Every attempt
// counts in the per-IP limit (SPEC §7: 10 sign-up attempts per IP per hour).
func (s *Server) handleSignup(w http.ResponseWriter, r *http.Request) {
	if userFrom(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	token := r.PostFormValue("convite")
	username := r.PostFormValue("username")
	password := r.PostFormValue("password")
	ipKey := "ip:" + s.clientIP(r)

	check, err := s.accounts.CheckInvite(ctx, token)
	if p, ok := inviteProblemFor(err); ok {
		s.signupPage(w, r, p.Status, signupData{Problem: &p})
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := signupData{Token: token, Inviter: check.Inviter, ExpiresIn: expiresIn(check.ExpiresAt.Sub(s.clock.Now()))}
	if len(username) <= maxEchoedUsername {
		d.Username = username
	}

	if blocked(s.signupPerIP, ipKey) {
		d.FormError = msgSignupTooMany
		s.signupPage(w, r, http.StatusTooManyRequests, d)
		return
	}
	fail(s.signupPerIP, ipKey)

	if password != r.PostFormValue("password_confirm") {
		d.ConfirmError = msgConfirmMismatch
		s.signupPage(w, r, http.StatusUnprocessableEntity, d)
		return
	}
	user, err := s.accounts.SignUp(ctx, token, username, password)
	if p, ok := inviteProblemFor(err); ok { // used or revoked in the meantime
		s.signupPage(w, r, p.Status, signupData{Problem: &p})
		return
	}
	switch {
	case errors.Is(err, accounts.ErrUsernameTaken):
		d.UsernameError = msgUsernameTaken
	case errors.Is(err, auth.ErrUsernameLength):
		d.UsernameError = msgUsernameLength
	case errors.Is(err, auth.ErrUsernameChars):
		d.UsernameError = msgUsernameChars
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
		s.signupPage(w, r, http.StatusUnprocessableEntity, d)
		return
	}

	if err := s.sessions.RenewToken(ctx); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.sessions.Put(ctx, sessionUserKey, user.ID)
	s.log.InfoContext(ctx, "signed up", slog.Int64("user_id", user.ID), slog.Int64("invited_by", check.InviterID))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
