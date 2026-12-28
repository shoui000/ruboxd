// Package notices keeps the announcements of the RU site that the Today page
// links to (docs/SPEC.md §3.6).
package notices

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// Shown is how many notices the Today page lists, newest first.
const Shown = 3

// Notice is an announcement to link to.
type Notice struct {
	Title string
	URL   string
}

// Sync stores the notices of the feed and forgets the expired ones and those
// the RU took down. The feed only holds the last 10 posts and the menus of a
// week push a notice out in one go, so a notice missing from it counts as
// taken down only if the feed still reaches back to when it was published.
func Sync(ctx context.Context, conn *sql.DB, feed scraper.Feed, now time.Time) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sync notices: %w", err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)

	inFeed := map[string]bool{}
	for _, n := range feed.Notices {
		inFeed[n.URL] = true
		if err := q.UpsertRUNotice(ctx, dbq.UpsertRUNoticeParams{Url: n.URL, Title: n.Title, PublishedAt: n.Published.UTC(), LastDay: n.LastDay}); err != nil {
			return fmt.Errorf("save notice %s: %w", n.URL, err)
		}
	}
	if !feed.Oldest.IsZero() {
		urls, err := q.ListRUNoticeURLsSince(ctx, feed.Oldest.UTC())
		if err != nil {
			return fmt.Errorf("list notices: %w", err)
		}
		for _, u := range urls {
			if inFeed[u] {
				continue
			}
			if err := q.DeleteRUNotice(ctx, u); err != nil {
				return fmt.Errorf("delete notice %s: %w", u, err)
			}
		}
	}
	if err := q.DeleteExpiredRUNotices(ctx, meals.Today(now)); err != nil {
		return fmt.Errorf("delete expired notices: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sync notices: %w", err)
	}
	return nil
}

// Active returns the notices to show at now, newest first, at most Shown.
func Active(ctx context.Context, conn *sql.DB, now time.Time) ([]Notice, error) {
	rows, err := dbq.New(conn).ListActiveRUNotices(ctx, dbq.ListActiveRUNoticesParams{Today: meals.Today(now), MaxRows: Shown})
	if err != nil {
		return nil, fmt.Errorf("list notices: %w", err)
	}
	var out []Notice
	for _, r := range rows {
		out = append(out, Notice{Title: r.Title, URL: r.Url})
	}
	return out, nil
}
