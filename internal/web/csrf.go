package web

import (
	"net/http"

	"github.com/shoui000/ruboxd/internal/auth"
)

// csrfField is the name of the hidden form field with the CSRF token; HTMX
// sends the same token in the X-CSRF-Token header (SPEC §7).
const csrfField = "csrf_token"

// csrf refuses every request that changes state (anything but GET, HEAD and
// OPTIONS) unless it carries the session's CSRF token. It runs inside the
// session middleware.
func (s *Server) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		got := r.Header.Get("X-CSRF-Token")
		if got == "" {
			// Bounded read: forms are small; uploads use their own limit later.
			r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
			got = r.PostFormValue(csrfField)
		}
		if !auth.ValidCSRF(r.Context(), s.sessions, got) {
			s.log.WarnContext(r.Context(), "csrf check failed", "method", r.Method, "path", r.URL.Path)
			http.Error(w, "Formulário expirado. Volte, recarregue a página e tente de novo.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// csrfToken returns the token to put in the page's forms.
func (s *Server) csrfToken(r *http.Request) (string, error) {
	return auth.CSRFToken(r.Context(), s.sessions)
}
