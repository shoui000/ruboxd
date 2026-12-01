// Package web holds the HTTP handlers, templates and static files.
package web

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// Server is the application's HTTP handler.
type Server struct {
	log *slog.Logger
	mux *http.ServeMux
	tpl *renderer
}

// NewServer wires every route. sourceURL is the "Código-fonte" link in the
// footer of every page (AGPL-3.0 §13).
func NewServer(log *slog.Logger, sourceURL string) (*Server, error) {
	a, err := newAssets()
	if err != nil {
		return nil, err
	}
	tpl, err := newRenderer(a, sourceURL)
	if err != nil {
		return nil, fmt.Errorf("load templates: %w", err)
	}
	s := &Server{log: log, mux: http.NewServeMux(), tpl: tpl}
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.Handle("GET /static/", staticHandler())
	// GET only, so a wrong method on a known path stays 405.
	s.mux.HandleFunc("GET /", s.handleNotFound)
	return s, nil
}

// page renders a page, logging a failure and answering a bare 500.
func (s *Server) page(w http.ResponseWriter, r *http.Request, status int, name string, p Page) {
	if err := s.tpl.render(w, status, name, p); err != nil {
		s.log.ErrorContext(r.Context(), "render page", slog.String("page", name), slog.Any("error", err))
		http.Error(w, "Erro interno.", http.StatusInternalServerError)
	}
}

func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	s.page(w, r, http.StatusNotFound, "notfound", Page{Title: "Página não encontrada", Plain: true})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	securityHeaders(rec.Header())
	s.mux.ServeHTTP(rec, r)
	s.log.LogAttrs(r.Context(), slog.LevelInfo, "http request",
		slog.String("method", r.Method),
		slog.String("path", r.URL.Path),
		slog.Int("status", rec.status),
		slog.Duration("duration", time.Since(start)),
	)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("ok\n"))
}

// securityHeaders sets the headers required by docs/SPEC.md §7 on every response.
// The CSP will gain the pinned HTMX/Chart.js CDN hosts when those are added.
func securityHeaders(h http.Header) {
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' https://fonts.googleapis.com; font-src https://fonts.gstatic.com; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
