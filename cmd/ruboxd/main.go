// Command ruboxd runs the ruboxd web application and its maintenance tasks.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata" // meal dates always use America/Sao_Paulo, even on distroless

	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/config"
	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/importer"
	"github.com/shoui000/ruboxd/internal/scraper"
	"github.com/shoui000/ruboxd/internal/web"
)

const usage = `uso: ruboxd <comando>

comandos:
  serve                  inicia o servidor web (padrão)
  migrate                aplica as migrations do banco
  createadmin <usuario>  cria o primeiro administrador
  scrape-once            importa o cardápio (RSS + 7 dias) uma vez e sai
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(ctx, os.Args[1:], os.Getenv, os.Stderr, log); err != nil {
		log.Error("ruboxd failed", slog.Any("error", err))
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer, log *slog.Logger) error {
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
			im, err := newImporter(conn, log)
			if err != nil {
				return err
			}
			return im.RunFull(ctx)
		}
		return serve(ctx, cfg, conn, log)
	case "createadmin":
		return fmt.Errorf("command %q is not implemented yet", cmd)
	case "help", "-h", "--help":
		_, _ = io.WriteString(stderr, usage)
		return nil
	default:
		_, _ = io.WriteString(stderr, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
}

// openDB opens the database inside the data directory and applies pending
// migrations, so a fresh container is ready without a separate step.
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

func newImporter(conn *sql.DB, log *slog.Logger) (*importer.Importer, error) {
	return importer.New(scraper.NewClient(), conn, clock.Real{}, log)
}

func serve(ctx context.Context, cfg config.Config, conn *sql.DB, log *slog.Logger) error {
	if cfg.ScrapeEnabled {
		im, err := newImporter(conn, log)
		if err != nil {
			return err
		}
		done := make(chan struct{})
		defer func() { <-done }() // let an in-flight import finish recording its run
		go func() {
			defer close(done)
			_ = importer.NewScheduler(im).Run(ctx, scraper.SleepContext)
		}()
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           web.NewServer(log),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second, // photo uploads on slow mobile links
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		log.Info("listening", slog.String("addr", cfg.Addr))
		errc <- srv.ListenAndServe()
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
