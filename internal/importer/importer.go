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

	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/menus"
	"github.com/shoui000/ruboxd/internal/notices"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// Fetcher is the part of scraper.Client the importer uses.
type Fetcher interface {
	RSS(ctx context.Context) (scraper.Feed, error)
	Day(ctx context.Context, date string) (menus []scraper.Menu, skipped []string, err error)
}

type fetchFunc func(context.Context) ([]scraper.Menu, []string, error)

const (
	// daysAhead is how many days after today a full run reads.
	daysAhead = 6
	// finishTimeout bounds recording a run's outcome after ctx is cancelled.
	finishTimeout = 5 * time.Second
)

// Importer fetches menus and saves them, recording every fetch in scrape_runs.
type Importer struct {
	fetch Fetcher
	store *menus.Store
	conn  *sql.DB
	q     *dbq.Queries
	clock clock.Clock
	log   *slog.Logger
}

// New returns an Importer. Times are evaluated in America/Sao_Paulo
// (meals.Location).
func New(f Fetcher, conn *sql.DB, clk clock.Clock, log *slog.Logger) *Importer {
	return &Importer{fetch: f, store: menus.NewStore(conn, clk), conn: conn, q: dbq.New(conn), clock: clk, log: log}
}

// CloseInterrupted marks runs left "running" by a process that died mid-fetch
// as errors ("interrupted"). Runs younger than staleRunAfter are left alone:
// another process may still be doing them. It runs at startup and at the
// start of every RunFull.
func (im *Importer) CloseInterrupted(ctx context.Context) error {
	now := im.clock.Now().UTC()
	n, err := im.q.CloseInterruptedScrapeRuns(ctx, dbq.CloseInterruptedScrapeRunsParams{
		FinishedAt:    sql.NullTime{Time: now, Valid: true},
		StartedBefore: now.Add(-staleRunAfter),
	})
	if err != nil {
		return fmt.Errorf("close interrupted scrape runs: %w", err)
	}
	if n > 0 {
		im.log.WarnContext(ctx, "closed interrupted scrape runs", slog.Int64("runs", n))
	}
	return nil
}

// staleRunAfter is how old a "running" run must be to count as interrupted.
// A fetch takes at most about 25 s (20 s timeout plus redirects) and saving
// is a short transaction, so a younger run may still belong to a live
// process: `scrape-once` started while `serve` is importing (issue #35).
const staleRunAfter = 10 * time.Minute

// RunFull imports the day pages for today and the next six days, then the
// RSS feed. The day page has priority over the feed (SPEC §3.4), so reading
// it first keeps a stale feed from creating a version that the page would
// replace right after; the feed fills in days the page does not have yet.
// A future day that is not published yet (404) is not an error. RunFull
// returns an error if any other fetch or save failed; the others still run.
// It stops early when ctx is cancelled.
func (im *Importer) RunFull(ctx context.Context) error {
	// A run left open less than staleRunAfter before startup is only closed
	// here, on the next hourly pass.
	errs := []error{im.CloseInterrupted(ctx)}
	today := im.clock.Now().In(meals.Location)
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
	errs = append(errs, im.importOne(ctx, menus.SourceRSS, "/rss.xml", im.fetchRSS))
	return errors.Join(errs...)
}

// fetchRSS reads the feed and syncs its notices. The menus that could be read
// are imported also when there is an error.
func (im *Importer) fetchRSS(ctx context.Context) ([]scraper.Menu, []string, error) {
	feed, err := im.fetch.RSS(ctx)
	syncErr := notices.Sync(ctx, im.conn, feed, im.clock.Now())
	if ctx.Err() != nil {
		syncErr = nil // a shutdown: importOne reports it, and the next run syncs again
	}
	return feed.Menus, feed.Skipped, errors.Join(err, syncErr)
}

// RunToday imports today's day page.
func (im *Importer) RunToday(ctx context.Context) error {
	return im.importDay(ctx, meals.Today(im.clock.Now()), false)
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
		if err := ctx.Err(); err != nil {
			errs = append(errs, err) // once, instead of one per remaining menu
			break
		}
		meal := []any{slog.String("date", m.Date), slog.String("kind", string(m.Kind)), slog.String("source", string(src))}
		for _, title := range m.Unknown {
			im.log.WarnContext(ctx, "unknown menu section", append(meal, slog.String("section", title))...)
		}
		for _, it := range m.Items {
			for _, mark := range it.Dish.Unknown {
				im.log.WarnContext(ctx, "unknown dish marker", append(meal, slog.String("dish", it.Dish.Name), slog.String("marker", mark))...)
			}
			if it.Dish.NotVegan {
				im.log.WarnContext(ctx, "dish published as vegan has lactose or egg, tag dropped", append(meal, slog.String("dish", it.Dish.Name))...)
			}
		}
		res, err := im.store.Save(ctx, m, src, sql.NullInt64{})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		switch res {
		case menus.NewVersion:
			created++
			im.log.InfoContext(ctx, "new menu version", meal...)
		case menus.NoticeOnly:
			im.log.InfoContext(ctx, "meal notice stored", append(meal, slog.String("notice", m.Notice))...)
		case menus.Superseded:
			im.log.DebugContext(ctx, "menu differs from a higher-priority version, kept", meal...)
		}
	}

	runErr := errors.Join(errs...)
	status, msg := "ok", sql.NullString{}
	switch {
	case runErr != nil && ctx.Err() != nil:
		// Stopped by a shutdown: not a scraper failure.
		status, msg = "cancelled", sql.NullString{String: runErr.Error(), Valid: true}
	case runErr != nil:
		status, msg = "error", sql.NullString{String: runErr.Error(), Valid: true}
		im.log.WarnContext(ctx, "scrape failed", slog.String("path", path), slog.Any("error", runErr))
	}
	// Record the outcome even if ctx was cancelled mid-run, but never let a
	// stuck database hold the shutdown.
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	err = im.q.FinishScrapeRun(finishCtx, dbq.FinishScrapeRunParams{
		FinishedAt: sql.NullTime{Time: im.clock.Now().UTC(), Valid: true}, Status: status, Error: msg, VersionsCreated: created, ID: runID,
	})
	if err != nil {
		return errors.Join(runErr, fmt.Errorf("finish scrape run %s: %w", path, err))
	}
	return runErr
}
