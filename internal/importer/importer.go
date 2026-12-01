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
	RSS(ctx context.Context) (menus []scraper.Menu, skipped []string, err error)
	Day(ctx context.Context, date string) (menus []scraper.Menu, skipped []string, err error)
}

type fetchFunc func(context.Context) ([]scraper.Menu, []string, error)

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

// RunFull imports the day pages for today and the next six days, then the
// RSS feed. The day page has priority over the feed (SPEC §3.4), so reading
// it first keeps a stale feed from creating a version that the page would
// replace right after; the feed fills in days the page does not have yet.
// A future day that is not published yet (404) is not an error. RunFull
// returns an error if any other fetch or save failed; the others still run.
// It stops early when ctx is cancelled.
func (im *Importer) RunFull(ctx context.Context) error {
	var errs []error
	today := im.clock.Now().In(im.loc)
	for i := range daysAhead + 1 {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		date := today.AddDate(0, 0, i).Format(time.DateOnly)
		errs = append(errs, im.importDay(ctx, date, i > 0))
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(append(errs, err)...)
	}
	errs = append(errs, im.importOne(ctx, menus.SourceRSS, "/rss.xml", im.fetch.RSS))
	return errors.Join(errs...)
}

// RunToday imports today's day page.
func (im *Importer) RunToday(ctx context.Context) error {
	return im.importDay(ctx, im.clock.Now().In(im.loc).Format(time.DateOnly), false)
}

func (im *Importer) importDay(ctx context.Context, date string, future bool) error {
	return im.importOne(ctx, menus.SourceHTML, "/cardapio/"+date, func(ctx context.Context) ([]scraper.Menu, []string, error) {
		got, skipped, err := im.fetch.Day(ctx, date)
		if future && errors.Is(err, scraper.ErrNotFound) {
			im.log.DebugContext(ctx, "day page not published yet", slog.String("date", date))
			return nil, nil, nil
		}
		return got, skipped, err
	})
}

func (im *Importer) importOne(ctx context.Context, src menus.Source, path string, fetch fetchFunc) error {
	runID, err := im.q.StartScrapeRun(ctx, dbq.StartScrapeRunParams{StartedAt: im.clock.Now().UTC(), Source: string(src), Url: path})
	if err != nil {
		return fmt.Errorf("start scrape run %s: %w", path, err)
	}

	var created int64
	var errs []error
	got, skipped, err := fetch(ctx)
	if err != nil {
		errs = append(errs, err)
	}
	for _, title := range skipped {
		im.log.InfoContext(ctx, "post is not a menu, skipped", slog.String("path", path), slog.String("title", title))
	}
	for _, m := range got {
		for _, title := range m.Unknown {
			im.log.WarnContext(ctx, "unknown menu section", slog.String("date", m.Date), slog.String("kind", string(m.Kind)), slog.String("section", title))
		}
		res, err := im.store.Save(ctx, m, src, sql.NullInt64{})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		switch res {
		case menus.NewVersion:
			created++
			im.log.InfoContext(ctx, "new menu version", slog.String("date", m.Date), slog.String("kind", string(m.Kind)), slog.String("source", string(src)))
		case menus.Superseded:
			im.log.DebugContext(ctx, "menu differs from a higher-priority version, kept", slog.String("date", m.Date), slog.String("kind", string(m.Kind)), slog.String("source", string(src)))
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
