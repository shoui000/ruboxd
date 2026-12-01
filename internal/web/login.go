package web

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/auth"
)

// Limiter is the rate limit of sign-in attempts (SPEC §7). auth.Limiter
// implements it; a nil Limiter means no limit.
type Limiter interface {
	Blocked(key string) (bool, time.Duration)
	Fail(key string)
	Reset(key string)
}

// sessionUserKey holds the signed-in user's id in the session.
const sessionUserKey = "user_id"

// Messages of the login page (SPEC §2).
const (
	msgBadCredentials = "Usuário ou senha incorretos."
	msgTooMany        = "Muitas tentativas seguidas. Espere alguns minutos e tente de novo."
	msgBanned         = "Esta conta está bloqueada. Fale com quem administra o site."
)

type loginData struct {
	Username string // kept after an error; the password never is
	Error    string
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if s.sessions.GetInt64(r.Context(), sessionUserKey) != 0 {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.loginPage(w, r, http.StatusOK, loginData{})
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request, status int, d loginData) {
	tok, err := s.csrfToken(r)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.page(w, r, status, "login", Page{Title: "Entrar", Plain: true, CSRF: tok, Data: d})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	username := r.PostFormValue("username")
	password := r.PostFormValue("password")
	ipKey := "ip:" + clientIP(r)
	// Only a well-formed username is a limiter key: a made-up one cannot
	// exist, and keying on it would let a script fill the limiter's map with
	// huge strings. The IP still counts.
	userKey := ""
	if u := auth.NormalizeUsername(username); auth.ValidateUsername(u) == nil {
		userKey = "user:" + u
	}
	d := loginData{}
	if len(username) <= maxEchoedUsername {
		d.Username = username // never echo a huge value back
	}

	// Blocked: answer without checking the password (SPEC §7).
	if blocked(s.loginPerIP, ipKey) || blocked(s.loginPerUser, userKey) {
		d.Error = msgTooMany
		s.loginPage(w, r, http.StatusTooManyRequests, d)
		return
	}

	user, err := s.accounts.Authenticate(ctx, username, password)
	switch {
	case errors.Is(err, accounts.ErrBadCredentials):
		fail(s.loginPerIP, ipKey)
		fail(s.loginPerUser, userKey)
		d.Error = msgBadCredentials
		s.loginPage(w, r, http.StatusUnauthorized, d)
		return
	case errors.Is(err, accounts.ErrBanned):
		d.Error = msgBanned
		s.loginPage(w, r, http.StatusForbidden, d)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}

	if s.loginPerUser != nil && userKey != "" {
		s.loginPerUser.Reset(userKey) // a right login clears the username's count
	}
	// A new session token at sign-in, so a token planted before the login
	// (session fixation) is worthless.
	if err := s.sessions.RenewToken(ctx); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.sessions.Put(ctx, sessionUserKey, user.ID)
	s.log.InfoContext(ctx, "signed in", slog.Int64("user_id", user.ID))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// serverError logs err and answers a bare 500.
func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "request failed", slog.String("path", r.URL.Path), slog.Any("error", err))
	http.Error(w, "Erro interno.", http.StatusInternalServerError)
}

// maxEchoedUsername bounds the username written back into the form after
// an error; valid ones have at most 20 characters.
const maxEchoedUsername = 64

// blocked and fail ignore a nil Limiter and an empty key.
func blocked(l Limiter, key string) bool {
	if l == nil || key == "" {
		return false
	}
	b, _ := l.Blocked(key)
	return b
}

func fail(l Limiter, key string) {
	if l != nil && key != "" {
		l.Fail(key)
	}
}

// clientIP is the address the request came from. Behind a reverse proxy it
// is the proxy's (issue #67 will read the real one from a trusted proxy).
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
