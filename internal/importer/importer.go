// Package importer fetches menus with the scraper and stores them as menu
// versions, recording every fetch in scrape_runs (docs/SPEC.md §3.3). It sits
// apart from package scraper because it depends on both scraper and menus.
package importer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"
	_ "time/tzdata" // meal windows are in America/Sao_Paulo on any host

	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/menus"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// Fetcher is the part of scraper.Client the importer uses.
type Fetcher interface {
	RSS(ctx context.Context) ([]scraper.Menu, error)
	Day(ctx context.Context, date string) ([]scraper.Menu, error)
}

// daysAhead is how many days after today a full run reads.
const daysAhead = 6

// Importer fetches menus and saves them, recording every fetch in scrape_runs.
type Importer struct {
	fetch Fetcher
	store *menus.Store
	q     *dbq.Queries
	clock clock.Clock
	log   *slog.Logger
	loc   *time.Location
}

// New returns an Importer. Times are evaluated in America/Sao_Paulo.
func New(f Fetcher, conn *sql.DB, clk clock.Clock, log *slog.Logger) (*Importer, error) {
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		return nil, fmt.Errorf("load timezone: %w", err)
	}
	return &Importer{fetch: f, store: menus.NewStore(conn, clk), q: dbq.New(conn), clock: clk, log: log, loc: loc}, nil
}

// RunFull imports the RSS feed and the day pages for today and the next
// six days. It returns an error if any fetch or save failed; the others
// still run.
func (im *Importer) RunFull(ctx context.Context) error {
	errs := []error{im.importOne(ctx, menus.SourceRSS, "/rss.xml", im.fetch.RSS)}
	today := im.clock.Now().In(im.loc)
	for i := range daysAhead + 1 {
		date := today.AddDate(0, 0, i).Format(time.DateOnly)
		errs = append(errs, im.importDay(ctx, date))
	}
	return errors.Join(errs...)
}

// RunToday imports today's day page.
func (im *Importer) RunToday(ctx context.Context) error {
	return im.importDay(ctx, im.clock.Now().In(im.loc).Format(time.DateOnly))
}

func (im *Importer) importDay(ctx context.Context, date string) error {
	return im.importOne(ctx, menus.SourceHTML, "/cardapio/"+date, func(ctx context.Context) ([]scraper.Menu, error) {
		return im.fetch.Day(ctx, date)
	})
}

func (im *Importer) importOne(ctx context.Context, src menus.Source, path string, fetch func(context.Context) ([]scraper.Menu, error)) error {
	runID, err := im.q.StartScrapeRun(ctx, dbq.StartScrapeRunParams{StartedAt: im.clock.Now().UTC(), Source: string(src), Url: path})
	if err != nil {
		return fmt.Errorf("start scrape run %s: %w", path, err)
	}

	var created int64
	var errs []error
	got, err := fetch(ctx)
	if err != nil {
		errs = append(errs, err)
	}
	for _, m := range got {
		for _, title := range m.Unknown {
			im.log.WarnContext(ctx, "unknown menu section", slog.String("date", m.Date), slog.String("kind", string(m.Kind)), slog.String("section", title))
		}
		res, err := im.store.Save(ctx, m, src)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if res == menus.NewVersion {
			created++
			im.log.InfoContext(ctx, "new menu version", slog.String("date", m.Date), slog.String("kind", string(m.Kind)), slog.String("source", string(src)))
		}
	}

	runErr := errors.Join(errs...)
	status, msg := "ok", sql.NullString{}
	if runErr != nil {
		status, msg = "error", sql.NullString{String: runErr.Error(), Valid: true}
		im.log.WarnContext(ctx, "scrape failed", slog.String("path", path), slog.Any("error", runErr))
	}
	// Record the outcome even if ctx was cancelled mid-run.
	finishCtx := context.WithoutCancel(ctx)
	err = im.q.FinishScrapeRun(finishCtx, dbq.FinishScrapeRunParams{
		FinishedAt: sql.NullTime{Time: im.clock.Now().UTC(), Valid: true}, Status: status, Error: msg, VersionsCreated: created, ID: runID,
	})
	if err != nil {
		return errors.Join(runErr, fmt.Errorf("finish scrape run %s: %w", path, err))
	}
	return runErr
}
