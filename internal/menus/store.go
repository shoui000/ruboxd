// Package menus stores imported menus as versions (docs/SPEC.md §3.4).
package menus

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// Source is where a menu version came from.
type Source string

const (
	SourceRSS    Source = "rss"
	SourceHTML   Source = "html"
	SourceAdmin  Source = "admin"
	SourceReport Source = "report"
)

// priority orders sources: a source never replaces the current version of a
// higher one, so the scraper cannot undo a correction and a stale RSS feed
// cannot flip-flop with the day page (SPEC §3.4).
var priority = map[Source]int{SourceRSS: 1, SourceHTML: 2, SourceAdmin: 3, SourceReport: 3}

// Result tells what Save did.
type Result int

const (
	Unchanged  Result = iota // same content as the current version; last_seen_at updated
	NewVersion               // content changed (or first import): a new current version
	NoticeOnly               // no dishes published; only the meal notice was stored
	Superseded               // different content, but the current version comes from a higher-priority source; nothing changed
	Empty                    // no dishes and no notice (e.g. a blank page); nothing changed
)

// Store writes menus to the database.
type Store struct {
	db    *sql.DB
	clock clock.Clock
}

// NewStore returns a Store using conn and clk.
func NewStore(conn *sql.DB, clk clock.Clock) *Store { return &Store{db: conn, clock: clk} }

// Save records one imported meal. Rules (SPEC §3.4):
//   - same hash as the current version: only last_seen_at changes;
//   - different hash: a new version becomes current and the old one is kept,
//     unless the current version comes from a higher-priority source
//     (rss < html < admin, report);
//   - no dishes (e.g. meal cancelled): the notice is stored and the current
//     version, if any, stays, so reviews keep pointing at what was published;
//   - no dishes and no notice: nothing changes.
//
// by is the user behind an admin or report version; it is required for those
// sources and must be empty for the scraper.
func (s *Store) Save(ctx context.Context, m scraper.Menu, src Source, by sql.NullInt64) (Result, error) {
	if err := validate(m, src, by); err != nil {
		return 0, fmt.Errorf("save menu %s %s: %w", m.Date, m.Kind, err)
	}
	if len(m.Items) == 0 && m.Notice == "" {
		return Empty, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("save menu %s %s: %w", m.Date, m.Kind, err)
	}
	defer tx.Rollback()

	res, err := s.save(ctx, dbq.New(tx), m, src, by)
	if err != nil {
		return 0, fmt.Errorf("save menu %s %s: %w", m.Date, m.Kind, err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("save menu %s %s: commit: %w", m.Date, m.Kind, err)
	}
	return res, nil
}

func validate(m scraper.Menu, src Source, by sql.NullInt64) error {
	if _, err := time.Parse(time.DateOnly, m.Date); err != nil {
		return fmt.Errorf("invalid date %q: %w", m.Date, err)
	}
	if _, ok := priority[src]; !ok {
		return fmt.Errorf("invalid source %q", src)
	}
	human := src == SourceAdmin || src == SourceReport
	if human != by.Valid {
		return fmt.Errorf("source %q: author required for admin and report versions only", src)
	}
	for i, it := range m.Items {
		if it.Dish.Key == "" {
			return fmt.Errorf("item %d (%q): empty dish key", i, it.Dish.Name)
		}
	}
	return nil
}

func (s *Store) save(ctx context.Context, q *dbq.Queries, m scraper.Menu, src Source, by sql.NullInt64) (Result, error) {
	now := s.clock.Now().UTC()
	mealID, err := q.UpsertMeal(ctx, dbq.UpsertMealParams{Date: m.Date, Kind: string(m.Kind)})
	if err != nil {
		return 0, fmt.Errorf("upsert meal: %w", err)
	}
	cur, err := q.CurrentMenuVersion(ctx, mealID)
	hasCur := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("current version: %w", err)
	}

	// The day page is the authority on cancellations; a stale RSS item must
	// not clear or replace a notice when the page already gave the menu.
	if !(src == SourceRSS && hasCur && Source(cur.Source) != SourceRSS) {
		if err := q.SetMealNotice(ctx, dbq.SetMealNoticeParams{Notice: m.Notice, ID: mealID}); err != nil {
			return 0, fmt.Errorf("set notice: %w", err)
		}
	}
	if len(m.Items) == 0 {
		return NoticeOnly, nil
	}

	hash := scraper.Hash(m.Items)
	if hasCur {
		if bytes.Equal(cur.ContentHash, hash[:]) {
			if err := q.TouchMenuVersion(ctx, dbq.TouchMenuVersionParams{LastSeenAt: now, ID: cur.ID}); err != nil {
				return 0, fmt.Errorf("touch version: %w", err)
			}
			return Unchanged, nil
		}
		if priority[src] < priority[Source(cur.Source)] {
			return Superseded, nil
		}
	}

	next, err := q.NextVersionNo(ctx, mealID)
	if err != nil {
		return 0, fmt.Errorf("next version: %w", err)
	}
	if err := q.ClearCurrentVersion(ctx, mealID); err != nil {
		return 0, fmt.Errorf("clear current: %w", err)
	}
	versionID, err := q.InsertMenuVersion(ctx, dbq.InsertMenuVersionParams{
		MealID: mealID, VersionNo: next, ContentHash: hash[:], Source: string(src),
		CreatedAt: now, LastSeenAt: now, CreatedBy: by,
	})
	if err != nil {
		return 0, fmt.Errorf("insert version: %w", err)
	}
	for i, it := range m.Items {
		dishID, err := dishID(ctx, q, it.Dish, now)
		if err != nil {
			return 0, err
		}
		err = q.InsertMenuItem(ctx, dbq.InsertMenuItemParams{
			MenuVersionID: versionID,
			Component:     it.Component,
			SectionTitle:  sql.NullString{String: it.SectionTitle, Valid: it.SectionTitle != ""},
			DishID:        dishID,
			Position:      int64(i),
			Tags:          tagsJSON(it.Dish.Tags),
		})
		if err != nil {
			return 0, fmt.Errorf("insert item %q: %w", it.Dish.Name, err)
		}
	}
	return NewVersion, nil
}

// dishID resolves a dish by alias (admin merges), then by key, creating it if new.
func dishID(ctx context.Context, q *dbq.Queries, d scraper.Dish, now time.Time) (int64, error) {
	if id, err := q.DishIDByAlias(ctx, d.Key); err == nil {
		return id, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("dish alias %q: %w", d.Key, err)
	}
	if id, err := q.DishIDByKey(ctx, d.Key); err == nil {
		// The dish keeps the tags it was last published with (allergens change).
		if err := q.UpdateDishTags(ctx, dbq.UpdateDishTagsParams{Tags: tagsJSON(d.Tags), ID: id}); err != nil {
			return 0, fmt.Errorf("update dish tags %q: %w", d.Key, err)
		}
		return id, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("dish %q: %w", d.Key, err)
	}
	id, err := q.InsertDish(ctx, dbq.InsertDishParams{NormKey: d.Key, DisplayName: d.Name, Tags: tagsJSON(d.Tags), CreatedAt: now})
	if err != nil {
		return 0, fmt.Errorf("insert dish %q: %w", d.Key, err)
	}
	return id, nil
}

func tagsJSON(tags []string) string {
	if len(tags) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(tags) // []string never fails to marshal
	return string(b)
}
