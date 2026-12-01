package web

import (
	"log/slog"
	"net/http"
)

// sessionUserKey holds the signed-in user's id in the session.
const sessionUserKey = "user_id"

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

// serverError logs err and answers a bare 500.
func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "request failed", slog.String("path", r.URL.Path), slog.Any("error", err))
	http.Error(w, "Erro interno.", http.StatusInternalServerError)
}
