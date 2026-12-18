// Package web holds the HTTP handlers, templates and static files.
package web

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/alexedwards/scs/v2"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/menus"
	"github.com/shoui000/ruboxd/internal/profile"
	"github.com/shoui000/ruboxd/internal/reviews"
	"github.com/shoui000/ruboxd/internal/stats"
	"github.com/shoui000/ruboxd/internal/storage"
	"github.com/shoui000/ruboxd/internal/today"
)

// Server is the application's HTTP handler.
type Server struct {
	files          storage.Storage // review photos; nil turns them off
	photoSlots     chan struct{}   // uploads being decoded (#71)
	uploadSlots    chan struct{}   // upload bodies held in memory
	app            http.Handler    // mux wrapped in sessions and CSRF
	sessions       *scs.SessionManager
	accounts       *accounts.Store
	clock          clock.Clock
	publicURL      string
	today          *today.Reader
	reviews        *reviews.Store
	profiles       *profile.Reader
	stats          *stats.Reader
	menus          *menus.Store
	trustedProxies []netip.Prefix

	loginPerIP, loginPerUser, signupPerIP Limiter
	log                                   *slog.Logger
	mux                                   *http.ServeMux
	tpl                                   *renderer
}

// NewServer wires every route.
func NewServer(log *slog.Logger, opts Options) (*Server, error) {
	a, err := newAssets()
	if err != nil {
		return nil, err
	}
	tpl, err := newRenderer(a, opts.SourceURL)
	if err != nil {
		return nil, fmt.Errorf("load templates: %w", err)
	}
	s := &Server{
		clock: opts.Clock, publicURL: opts.BaseURL, today: opts.Today, reviews: opts.Reviews, profiles: opts.Profiles, stats: opts.Stats, menus: opts.Menus, trustedProxies: opts.TrustedProxies,
		log: log, mux: http.NewServeMux(), tpl: tpl, sessions: opts.Sessions,
		files: opts.Photos, photoSlots: make(chan struct{}, photoSlots), uploadSlots: make(chan struct{}, uploadSlots),
		accounts: opts.Accounts, loginPerIP: opts.LoginPerIP, loginPerUser: opts.LoginPerUsername, signupPerIP: opts.SignupPerIP,
	}
	if s.clock == nil {
		s.clock = clock.Real{}
	}
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.Handle("GET /static/", staticHandler())
	if s.sessions != nil && s.accounts != nil {
		s.mux.HandleFunc("GET /login", s.handleLoginPage)
		s.mux.HandleFunc("POST /login", s.handleLogin)
		s.mux.HandleFunc("POST /sair", s.handleLogout)
		if s.today != nil {
			s.mux.HandleFunc("GET /{$}", s.handleToday)
			s.mux.HandleFunc("GET /refeicoes/{id}", s.handleMeal)
		} else {
			s.mux.HandleFunc("GET /{$}", s.handleHome)
		}
		s.mux.HandleFunc("GET /cadastro", s.handleSignupPage)
		s.mux.HandleFunc("POST /cadastro", s.handleSignup)
		s.mux.HandleFunc("GET /convites", s.handleInvites)
		if s.reviews != nil {
			s.mux.HandleFunc("GET /avaliar/{id}", s.handleReviewForm)
			s.mux.HandleFunc("POST /avaliar/{id}", s.handleSaveReview)
			s.mux.HandleFunc("POST /marcacoes/{id}/desmarcar", s.handleUntag)
			s.mux.HandleFunc("POST /avaliacoes/{id}/curtir", s.handleLike)
			if s.files != nil {
				s.mux.HandleFunc(routeAddPhoto, s.handleAddPhoto)
				s.mux.HandleFunc("GET /fotos/{key}", s.handlePhoto)
				s.mux.HandleFunc("POST /fotos/{id}/apagar", s.handleDeletePhoto)
			}
			// The gate lets only admins reach /admin (SPEC §2).
			s.mux.HandleFunc("GET /admin/avaliacoes/{id}", s.handleModeratePage)
			s.mux.HandleFunc("POST /admin/avaliacoes/{id}", s.handleModerate)
			s.mux.HandleFunc("GET /admin/pendentes", s.handleAdminPending)
			s.mux.HandleFunc("POST /admin/pendentes/{id}", s.handleAdminDecide)
		}
		s.mux.HandleFunc("POST /convites", s.handleCreateInvite)
		if s.profiles != nil {
			s.mux.HandleFunc("GET /perfil", s.handleProfile)
			s.mux.HandleFunc("GET /perfil/avaliacoes", s.handleMyReviews)
		}
		if s.stats != nil {
			s.mux.HandleFunc("GET /pratos", s.handleDishes)
			s.mux.HandleFunc("GET /pratos/{id}", s.handleDish)
			s.mux.HandleFunc("GET /estatisticas", s.handleStats)
		}
		// The gate lets only admins reach /admin (SPEC §2).
		s.mux.HandleFunc("GET /admin", s.handleAdmin)
		s.mux.HandleFunc("GET /admin/usuarios", s.handleAdminUsers)
		if s.menus != nil {
			s.mux.HandleFunc("GET /admin/pratos", s.handleAdminDishes)
			s.mux.HandleFunc("GET /admin/pratos/juntar", s.handleMergePage)
			s.mux.HandleFunc("POST /admin/pratos/juntar", s.handleMerge)
			if s.today != nil {
				s.mux.HandleFunc("GET /admin/cardapio", s.handleMenuEdit)
				s.mux.HandleFunc("POST /admin/cardapio", s.handleMenuSave)
			}
		}
		s.mux.HandleFunc("GET /admin/usuarios/{id}/banir", s.handleBanPage)
		s.mux.HandleFunc("POST /admin/usuarios/{id}/banir", s.handleBan)
		s.mux.HandleFunc("POST /admin/usuarios/{id}/senha", s.handleCreateReset)
		s.mux.HandleFunc("GET /admin/usuarios/{id}/convites", s.handleAdminInvites)
		s.mux.HandleFunc("POST /admin/usuarios/{id}/convites/{invite}/revogar", s.handleAdminRevokeInvite)
		s.mux.HandleFunc("GET /redefinir", s.handleResetPage)
		s.mux.HandleFunc("POST /redefinir", s.handleReset)
	}
	// GET only, so a wrong method on a known path stays 405.
	s.mux.HandleFunc("GET /", s.handleNotFound)

	s.app = s.mux
	if s.sessions != nil {
		var h http.Handler = s.mux
		if s.accounts != nil {
			h = s.gate(h)
		}
		s.app = s.sessions.LoadAndSave(s.csrf(h))
	}
	return s, nil
}

// Options configures a Server.
type Options struct {
	// SourceURL is the "Código-fonte" link in the footer of every page
	// (AGPL-3.0 §13).
	SourceURL string
	// Sessions loads and saves the session of every page request and
	// enables the CSRF check. Nil serves without sessions (tests of pages
	// that do not need one).
	Sessions *scs.SessionManager
	// Accounts enables sign-in and sign-up (with Sessions).
	Accounts *accounts.Store
	// Clock is the time of pages that show durations; nil means the wall
	// clock.
	Clock clock.Clock
	// Today loads the Today page; nil shows the placeholder home page.
	Today *today.Reader
	// Reviews enables the review form.
	Reviews *reviews.Store
	// Profiles enables the Profile page.
	Profiles *profile.Reader
	// Stats enables the Pratos and Estatísticas pages.
	Stats *stats.Reader
	// Menus enables the admin's Pratos tab (merging dishes).
	Menus *menus.Store
	// Photos holds the review photos (SPEC §6); with Reviews it enables
	// uploading and serving them.
	Photos storage.Storage
	// TrustedProxies are the reverse proxies whose X-Forwarded-For is
	// believed (RUBOXD_TRUSTED_PROXIES).
	TrustedProxies []netip.Prefix
	// BaseURL is the public address for links sent outside the site
	// (invites); empty means the address of the request.
	BaseURL string
	// LoginPerIP and LoginPerUsername limit failed sign-ins (SPEC §7);
	// nil means no limit.
	LoginPerIP, LoginPerUsername Limiter
	// SignupPerIP limits sign-up attempts (SPEC §7); nil means no limit.
	SignupPerIP Limiter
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
	if r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, "/static/") {
		s.mux.ServeHTTP(rec, r) // no session: no database read per asset
	} else {
		s.app.ServeHTTP(rec, r)
	}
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
	h.Set("Content-Security-Policy", contentSecurityPolicy)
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
