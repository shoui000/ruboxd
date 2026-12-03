package web

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/db/dbq"
)

type ctxKey int

const userCtxKey ctxKey = iota

// userFrom returns the signed-in user the gate put in the context, or nil.
func userFrom(r *http.Request) *dbq.User {
	u, _ := r.Context().Value(userCtxKey).(*dbq.User)
	return u
}

// publicPath reports the routes that need no session (AGENTS.md: everything
// outside /login, /cadastro and /static needs one; /redefinir is the password
// reset link, opened by someone who cannot sign in; /static and /healthz
// never reach the gate).
func publicPath(p string) bool {
	return p == "/login" || p == "/cadastro" || strings.HasPrefix(p, "/cadastro/") || p == "/redefinir"
}

// gate denies by default: every route needs a signed-in user unless
// publicPath says otherwise, and /admin needs an admin. The user is read
// from the database on every request, so a ban ends the session at once
// (SPEC §2). It runs inside the session and CSRF middleware.
func (s *Server) gate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var user *dbq.User
		if id := s.sessions.GetInt64(ctx, sessionUserKey); id != 0 {
			u, err := s.accounts.ByID(ctx, id)
			switch {
			case errors.Is(err, sql.ErrNoRows) || (err == nil && u.BannedAt.Valid):
				s.log.InfoContext(ctx, "session ended", slog.Int64("user_id", id), slog.Bool("banned", err == nil))
				if err := s.sessions.Destroy(ctx); err != nil {
					s.serverError(w, r, err)
					return
				}
			case err != nil:
				s.serverError(w, r, err)
				return
			default:
				user = &u
				ctx = context.WithValue(ctx, userCtxKey, user)
				r = r.WithContext(ctx)
			}
		}

		switch {
		case publicPath(r.URL.Path):
		case user == nil:
			if r.Header.Get("HX-Request") == "true" {
				// htmx follows this header instead of swapping in the login page.
				w.Header().Set("HX-Redirect", "/login")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		case (r.URL.Path == "/admin" || strings.HasPrefix(r.URL.Path, "/admin/")) && user.Role != accounts.RoleAdmin:
			s.page(w, r, http.StatusForbidden, "forbidden", s.pageFor(r, "Acesso negado", ""))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// pageFor starts a Page for the signed-in user, with the CSRF token for its
// forms and HTMX requests.
func (s *Server) pageFor(r *http.Request, title, nav string) Page {
	p := Page{Title: title, Nav: nav}
	if u := userFrom(r); u != nil {
		p.User = &User{Username: u.Username}
	}
	if tok, err := s.csrfToken(r); err == nil {
		p.CSRF = tok
	}
	return p
}

// handleHome is the home page until the Today page exists.
func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	s.page(w, r, http.StatusOK, "home", s.pageFor(r, "Hoje", "hoje"))
}

// handleLogout ends the session (SPEC §2: "Sair da conta" is a POST).
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.sessions.Destroy(r.Context()); err != nil {
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
