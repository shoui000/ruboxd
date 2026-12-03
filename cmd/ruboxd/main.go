// Command ruboxd runs the ruboxd web application and its maintenance tasks.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // meal dates always use America/Sao_Paulo, even on distroless

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/auth"
	"github.com/shoui000/ruboxd/internal/backup"
	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/config"
	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/importer"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/menus"
	"github.com/shoui000/ruboxd/internal/profile"
	"github.com/shoui000/ruboxd/internal/reviews"
	"github.com/shoui000/ruboxd/internal/scraper"
	"github.com/shoui000/ruboxd/internal/stats"
	"github.com/shoui000/ruboxd/internal/storage"
	"github.com/shoui000/ruboxd/internal/today"
	"github.com/shoui000/ruboxd/internal/web"
)

const usage = `uso: ruboxd <comando>

comandos:
  serve                  inicia o servidor web (padrão)
  migrate                aplica as migrations do banco
  createadmin <usuario>  cria um administrador (pede a senha no terminal,
                         ou lê uma linha da entrada padrão)
  scrape-once            importa o cardápio (RSS + 7 dias) uma vez e sai
  backup <arquivo>       copia o banco para <arquivo>, com o servidor rodando
  resetlink <usuario>    gera um link de troca de senha (24 h), inclusive de
                         administrador
  healthcheck            confere se o servidor responde em /healthz (usado
                         pelo HEALTHCHECK da imagem, que não tem shell)
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stderr, log); err != nil {
		log.Error("ruboxd failed", slog.Any("error", err))
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stderr io.Writer, log *slog.Logger) error {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve", "migrate", "scrape-once":
		cfg, err := config.Load(getenv)
		if err != nil {
			return err
		}
		conn, err := openDB(ctx, cfg, log)
		if err != nil {
			return err
		}
		defer conn.Close()
		switch cmd {
		case "migrate":
			return nil
		case "scrape-once":
			im := newImporter(conn, log)
			if err := im.CloseInterrupted(ctx); err != nil {
				return err
			}
			return im.RunFull(ctx)
		}
		background, err := scheduler(ctx, cfg, conn, log)
		if err != nil {
			return err
		}
		store := auth.NewSessionStore(conn, clock.Real{})
		cleanup := func(ctx context.Context) error { return store.CleanExpired(ctx, scraper.SleepContext, log) }
		opts, err := webOptions(cfg, conn, store, log)
		if err != nil {
			return err
		}
		return serve(ctx, cfg, log, opts, together(log, background, cleanup, backups(cfg, conn, log)))
	case "backup":
		if len(args) != 2 {
			_, _ = io.WriteString(stderr, usage)
			return errors.New("backup needs exactly one file name")
		}
		cfg, err := config.Load(getenv)
		if err != nil {
			return err
		}
		// Copy the database as it is: no migrations (the copy before an
		// upgrade must be the old database) and no new empty database when
		// RUBOXD_DATA_DIR is wrong.
		path := filepath.Join(cfg.DataDir, "ruboxd.db")
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("backup: no database at %s: %w", path, err)
		}
		conn, err := db.Open(ctx, path)
		if err != nil {
			return err
		}
		defer conn.Close()
		if err := backup.Snapshot(ctx, conn, args[1]); err != nil {
			return err
		}
		log.Info("database backup written", slog.String("file", args[1]))
		return nil
	case "createadmin":
		if len(args) != 2 {
			_, _ = io.WriteString(stderr, usage)
			return errors.New("createadmin needs exactly one username")
		}
		return createAdmin(ctx, args[1], getenv, stdin, stderr, log)
	case "resetlink":
		if len(args) != 2 {
			_, _ = io.WriteString(stderr, usage)
			return errors.New("resetlink needs exactly one username")
		}
		return resetLink(ctx, args[1], getenv, stderr, log)
	case "healthcheck":
		return healthcheck(ctx, getenv)
	case "help", "-h", "--help":
		_, _ = io.WriteString(stderr, usage)
		return nil
	default:
		_, _ = io.WriteString(stderr, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
}

// createAdmin creates an admin account. The username is checked before the
// password is asked, so a typo does not cost typing the password twice.
func createAdmin(ctx context.Context, username string, getenv func(string) string, stdin io.Reader, stderr io.Writer, log *slog.Logger) error {
	username = auth.NormalizeUsername(username)
	if err := auth.ValidateUsername(username); err != nil {
		return fmt.Errorf("createadmin %q: %w", username, err)
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	password, err := readPassword(ctx, stdin, stderr)
	if err != nil {
		return err
	}
	conn, err := openDB(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer conn.Close()
	u, err := accounts.NewStore(conn, clock.Real{}, auth.Hasher{}).CreateAdmin(ctx, username, password)
	if err != nil {
		return err
	}
	log.Info("admin created", slog.Int64("user_id", u.ID), slog.String("username", u.Username))
	return nil
}

// resetLink prints a password reset link for username. It is the only way
// to get an admin's link (#112): only who runs the server can use it. The
// link goes to the terminal, never to the log.
func resetLink(ctx context.Context, username string, getenv func(string) string, out io.Writer, log *slog.Logger) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	// No new empty database when RUBOXD_DATA_DIR is wrong.
	path := filepath.Join(cfg.DataDir, "ruboxd.db")
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("resetlink: no database at %s: %w", path, err)
	}
	conn, err := openDB(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer conn.Close()
	token, expires, err := accounts.NewStore(conn, clock.Real{}, auth.Hasher{}).OperatorPasswordReset(ctx, username)
	if err != nil {
		return fmt.Errorf("resetlink %q: %w", username, err)
	}
	link := strings.TrimRight(cfg.BaseURL, "/") + "/redefinir?token=" + token
	note := ""
	if cfg.BaseURL == "" {
		note = " (ponha o endereço do site antes; RUBOXD_BASE_URL não está definido)"
	}
	_, err = fmt.Fprintf(out, "Link de troca de senha de %s%s, vale até %s:\n%s\n",
		auth.NormalizeUsername(username), note, expires.In(meals.Location).Format("02/01 15:04"), link)
	if err != nil {
		return fmt.Errorf("resetlink: %w", err)
	}
	log.Info("password reset link created", slog.String("via", "cli"))
	return nil
}

// openDB opens the database inside the data directory and applies pending
// migrations, so a fresh container is ready without a separate step.
// backups is the task that copies the database to DataDir/backups every
// cfg.BackupEvery, or nil when the copies are off.
func backups(cfg config.Config, conn *sql.DB, log *slog.Logger) func(context.Context) error {
	if cfg.BackupEvery == 0 {
		return nil
	}
	return backup.Scheduler{
		DB:    conn,
		Dir:   filepath.Join(cfg.DataDir, "backups"),
		Every: cfg.BackupEvery,
		Keep:  cfg.BackupKeep,
		Clock: clock.Real{},
		Log:   log,
		Sleep: scraper.SleepContext,
	}.Run
}

func openDB(ctx context.Context, cfg config.Config, log *slog.Logger) (*sql.DB, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	conn, err := db.Open(ctx, filepath.Join(cfg.DataDir, "ruboxd.db"))
	if err != nil {
		return nil, err
	}
	n, err := db.Migrate(ctx, conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	log.Info("database ready", slog.Int("migrations_applied", n))
	return conn, nil
}

func newImporter(conn *sql.DB, log *slog.Logger) *importer.Importer {
	return importer.New(scraper.NewClient(), conn, clock.Real{}, log)
}

// scheduler returns the scraper schedule to run alongside the server, or nil
// when RUBOXD_SCRAPE_ENABLED is false. It closes runs a dead process left open.
func scheduler(ctx context.Context, cfg config.Config, conn *sql.DB, log *slog.Logger) (func(context.Context) error, error) {
	if !cfg.ScrapeEnabled {
		return nil, nil
	}
	im := newImporter(conn, log)
	if err := im.CloseInterrupted(ctx); err != nil {
		return nil, err
	}
	return func(ctx context.Context) error {
		return importer.NewScheduler(im).Run(ctx, scraper.SleepContext)
	}, nil
}

// webOptions assembles what the web server needs from the configuration
// and the database.
func webOptions(cfg config.Config, conn *sql.DB, sessions *auth.SessionStore, log *slog.Logger) (web.Options, error) {
	users := accounts.NewStore(conn, clock.Real{}, auth.Hasher{})
	users.InviteTTL = cfg.InviteTTL
	// SPEC §6: /data/uploads/ab/cd/<key>.jpg.
	files, err := storage.NewDisk(filepath.Join(cfg.DataDir, "uploads"))
	if err != nil {
		return web.Options{}, err
	}
	return web.Options{
		SourceURL:      cfg.SourceURL,
		BaseURL:        cfg.BaseURL,
		TrustedProxies: cfg.TrustedProxies,
		Sessions:       auth.NewSessionManager(sessions, cfg.SecureCookies),
		Accounts:       users,
		Today:          today.NewReader(conn, cfg.MealOpens),
		Profiles:       profile.NewReader(conn),
		Stats:          stats.NewReader(conn),
		Menus:          menus.NewStore(conn, clock.Real{}),
		Reviews:        reviews.NewStore(conn, clock.Real{}, cfg.MealOpens, files),
		Photos:         files,
		// SPEC §7. Kept in memory: a restart clears the counts.
		LoginPerIP:       limiter(auth.LoginPerIP, "login_per_ip", log),
		LoginPerUsername: limiter(auth.LoginPerUsername, "login_per_username", log),
		SignupPerIP:      limiter(auth.SignupPerIP, "signup_per_ip", log),
	}, nil
}

// limiter returns a Limiter enforcing l that logs a warning when its map is
// full: new keys are then blocked, so the site is likely under attack.
func limiter(l auth.Limit, name string, log *slog.Logger) *auth.Limiter {
	lim := l.New(clock.Real{})
	lim.OnFull = func() {
		log.Warn("rate limiter full: new keys are blocked", slog.String("limiter", name))
	}
	return lim
}

// together runs the non-nil tasks side by side and returns when all have
// returned. A task that stops with an error other than a cancellation is
// logged right away, while the others keep running: the scraper must not
// stop silently until the next shutdown because the session cleanup still
// runs. It returns nil when there is no task.
func together(log *slog.Logger, tasks ...func(context.Context) error) func(context.Context) error {
	var live []func(context.Context) error
	for _, t := range tasks {
		if t != nil {
			live = append(live, t)
		}
	}
	if len(live) == 0 {
		return nil
	}
	return func(ctx context.Context) error {
		errs := make(chan error, len(live))
		for _, t := range live {
			go func() { errs <- t(ctx) }()
		}
		for range live {
			if err := <-errs; err != nil && !errors.Is(err, context.Canceled) {
				log.Error("background task stopped", slog.Any("error", err))
			}
		}
		return nil
	}
}

// backgroundStopTimeout bounds how long serve waits for the background task
// after asking it to stop.
var backgroundStopTimeout = 10 * time.Second

// serve runs the HTTP server until ctx is cancelled. background, if not nil,
// starts once the port is taken (so a busy port never triggers a scrape),
// runs alongside the server, and is stopped and waited for before serve
// returns, for at most backgroundStopTimeout.
func serve(ctx context.Context, cfg config.Config, log *slog.Logger, opts web.Options, background func(context.Context) error) error {
	l, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Addr, err)
	}
	if background != nil {
		bgCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		// Let an in-flight import finish recording its run before returning.
		defer func() {
			cancel()
			select {
			case <-done:
			case <-time.After(backgroundStopTimeout):
				log.Error("background task did not stop in time", slog.Duration("waited", backgroundStopTimeout))
			}
		}()
		go func() {
			defer close(done)
			if err := background(bgCtx); err != nil && !errors.Is(err, context.Canceled) {
				log.Error("background task stopped", slog.Any("error", err))
			}
		}()
	}

	handler, err := web.NewServer(log, opts)
	if err != nil {
		l.Close()
		return err
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second, // photo uploads on slow mobile links
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		log.Info("listening", slog.String("addr", cfg.Addr))
		errc <- srv.Serve(l)
	}()

	select {
	case err := <-errc:
		return fmt.Errorf("listen on %s: %w", cfg.Addr, err)
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("listen on %s: %w", cfg.Addr, err)
	}
	return nil
}
