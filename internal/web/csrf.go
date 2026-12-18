package web

import (
	"errors"
	"net/http"

	"github.com/shoui000/ruboxd/internal/auth"
)

// csrfField is the name of the hidden form field with the CSRF token; HTMX
// sends the same token in the X-CSRF-Token header (SPEC §7).
const csrfField = "csrf_token"

// Body limits of the requests that change state. Forms are a few KB; the
// photo upload leaves room over photos.MaxBytes, so a photo a bit too large
// still gets the friendly message of the review page.
const (
	maxFormBody   = 1 << 20
	maxUploadBody = 16 << 20
)

// routeAddPhoto is the only route that takes a file.
const routeAddPhoto = "POST /avaliar/{id}/fotos"

// bodyLimit returns how many bytes the body of r may have, and whether r
// goes to the upload route. Only a session with a user gets the upload
// limit: the body is read before the token and the gate are checked, so
// anyone else stays at the form limit. A banned user's stale session still
// gets it once, until the gate ends it, within uploadsPerUser.
func (s *Server) bodyLimit(r *http.Request) (limit int64, upload bool, user int64) {
	_, pattern := s.mux.Handler(r)
	if pattern != routeAddPhoto {
		return maxFormBody, false, 0
	}
	if user = s.sessions.GetInt64(r.Context(), sessionUserKey); user == 0 {
		return maxFormBody, true, 0
	}
	return maxUploadBody, true, user
}

// parseBody parses the form of r, multipart or not, keeping it all in
// memory: the body is already bounded by limit, and the container cannot
// write temporary files. It reports whether the body went over the limit;
// other parse errors are left for the handler, as before.
func parseBody(r *http.Request, limit int64) (tooLarge bool) {
	// ParseForm reads url-encoded bodies and skips multipart ones. Its error
	// must be checked here: ParseMultipartForm answers ErrNotMultipart for a
	// url-encoded body and drops the error of reading it.
	err := r.ParseForm()
	if err == nil {
		err = r.ParseMultipartForm(limit)
	}
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

// csrf refuses every request that changes state (anything but GET, HEAD and
// OPTIONS) unless it carries the session's CSRF token. It runs inside the
// session middleware. It also bounds the body of those requests, whether the
// token comes in the header or in the form.
func (s *Server) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		limit, upload, user := s.bodyLimit(r)
		header := r.Header.Get("X-CSRF-Token")
		// A token in the header is checked before taking an upload slot;
		// one in the form can only be checked after reading the body.
		if header != "" && !auth.ValidCSRF(r.Context(), s.sessions, header) {
			s.csrfFailed(w, r)
			return
		}
		if user != 0 {
			if ok, refusal := s.uploads.acquire(user); !ok {
				status := http.StatusTooManyRequests
				if refusal == msgServerBusy {
					status = http.StatusServiceUnavailable
				}
				s.log.WarnContext(r.Context(), "upload refused", "user_id", user, "reason", refusal)
				http.Error(w, refusal, status)
				return
			}
			// Held until the handler is done with the parsed form.
			defer s.uploads.release(user)
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if header == "" {
			if parseBody(r, limit) {
				s.tooLarge(w, r, limit, upload)
				return
			}
			if !auth.ValidCSRF(r.Context(), s.sessions, r.PostFormValue(csrfField)) {
				s.csrfFailed(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// csrfFailed answers a request without the session's CSRF token.
func (s *Server) csrfFailed(w http.ResponseWriter, r *http.Request) {
	s.log.WarnContext(r.Context(), "csrf check failed", "method", r.Method, "path", r.URL.Path)
	http.Error(w, "Formulário expirado. Volte, recarregue a página e tente de novo.", http.StatusForbidden)
}

// tooLarge answers a body over limit. A photo sent without a signed-in
// session only went over the form limit: the session ended, and saying so
// leads the user back to the login.
func (s *Server) tooLarge(w http.ResponseWriter, r *http.Request, limit int64, upload bool) {
	if upload && limit != maxUploadBody {
		s.csrfFailed(w, r)
		return
	}
	s.log.WarnContext(r.Context(), "request body too large", "method", r.Method, "path", r.URL.Path)
	msg := "O envio passou do tamanho máximo. Volte e tente de novo."
	if upload {
		msg = msgPhotoTooLarge + " Volte e escolha outra."
	}
	http.Error(w, msg, http.StatusRequestEntityTooLarge)
}

// csrfToken returns the token to put in the page's forms.
func (s *Server) csrfToken(r *http.Request) (string, error) {
	return auth.CSRFToken(r.Context(), s.sessions)
}
