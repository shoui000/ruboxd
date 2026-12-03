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
	Superseded               // the current version or notice comes from a higher-priority source; nothing changed
	Empty                    // no dishes and no notice (e.g. a blank page); nothing changed
	Renamed                  // admin/report with the same content: only dish names were corrected
)

// Store writes menus to the database.
type Store struct {
	db    *sql.DB
	clock clock.Clock
}

// NewStore returns a Store using conn and clk.
func NewStore(conn *sql.DB, clk clock.Clock) *Store { return &Store{db: conn, clock: clk} }

// Save records one imported meal. Rules (SPEC §3.4):
//   - same hash as the current version: only last_seen_at changes, except
//     that admin/report (Renamed) or a source above the current one fix the
//     spelling of the dish names;
//   - different hash: a new version becomes current and the old one is kept,
//     unless the current version comes from a higher-priority source
//     (rss < html < admin, report);
//   - no dishes (e.g. meal cancelled): the notice is stored and the current
//     version, if any, stays, so reviews keep pointing at what was published;
//   - no dishes and no notice: nothing changes;
//   - the notice follows its own source: a lower-priority source never
//     writes or clears a notice written by a higher one.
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
	meal, err := q.GetMeal(ctx, dbq.GetMealParams{Date: m.Date, Kind: string(m.Kind)})
	if err != nil {
		return 0, fmt.Errorf("get meal: %w", err)
	}

	cur, err := q.CurrentMenuVersion(ctx, mealID)
	hasCur := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("current version: %w", err)
	}

	// The notice follows its own source: a lower-priority source never
	// writes or clears a notice written by a higher one, also when its menu
	// ends up discarded. A source below the day page also leaves the notice
	// alone once the menu came from the page or above: the page is the
	// authority on cancellations (#33), so it still announces over an admin
	// correction.
	noticeAllowed := priority[src] >= priority[Source(meal.NoticeSource)] &&
		(!hasCur || priority[src] >= min(priority[Source(cur.Source)], priority[SourceHTML]))
	if noticeAllowed && m.Notice != meal.Notice {
		noticeSrc := string(src)
		if m.Notice == "" {
			noticeSrc = "" // cleared: any source may announce again
		}
		if _, err := q.SetMealNotice(ctx, dbq.SetMealNoticeParams{Notice: m.Notice, NoticeSource: noticeSrc, ID: mealID}); err != nil {
			return 0, fmt.Errorf("set notice: %w", err)
		}
	}
	if len(m.Items) == 0 {
		if !noticeAllowed {
			return Superseded, nil
		}
		return NoticeOnly, nil
	}

	hash, err := resolvedHash(ctx, q, m.Items)
	if err != nil {
		return 0, err
	}
	if hasCur {
		if bytes.Equal(cur.ContentHash, hash[:]) {
			if err := q.TouchMenuVersion(ctx, dbq.TouchMenuVersionParams{LastSeenAt: now, ID: cur.ID}); err != nil {
				return 0, fmt.Errorf("touch version: %w", err)
			}
			// The hash ignores spelling. A human correction, or the day page
			// over an RSS version ("FRANGO GRELHADO"), fixes the dish names.
			human := src == SourceAdmin || src == SourceReport
			if !human && priority[src] <= priority[Source(cur.Source)] {
				return Unchanged, nil
			}
			res, err := renameDishes(ctx, q, m.Items, m.Date, human)
			if err != nil || !human {
				return Unchanged, err
			}
			return res, nil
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
		dishID, err := dishID(ctx, q, it.Dish, m.Date, now)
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

// resolvedHash hashes the items with each dish key replaced by the key of the
// dish an admin merged it into, so two aliases of one dish hash the same.
func resolvedHash(ctx context.Context, q *dbq.Queries, items []scraper.Item) ([32]byte, error) {
	resolved := make([]scraper.Item, len(items))
	for i, it := range items {
		key, err := q.DishKeyByAlias(ctx, it.Dish.Key)
		switch {
		case err == nil:
			it.Dish.Key = key
		case !errors.Is(err, sql.ErrNoRows):
			return [32]byte{}, fmt.Errorf("dish alias %q: %w", it.Dish.Key, err)
		}
		resolved[i] = it
	}
	return scraper.Hash(resolved), nil
}

// renameDishes applies a correction that only changes spelling, which the
// hash ignores: the dishes take the names given. Aliased dishes keep their
// own name. A human correction always renames; the day page over an RSS
// version (not human) follows the rule of dishID and leaves a dish alone
// when a newer meal published it (issue #34).
func renameDishes(ctx context.Context, q *dbq.Queries, items []scraper.Item, date string, human bool) (Result, error) {
	res := Unchanged
	for _, it := range items {
		id, err := q.DishIDByKey(ctx, it.Dish.Key)
		if errors.Is(err, sql.ErrNoRows) {
			continue // reached through an alias
		}
		if err != nil {
			return 0, fmt.Errorf("dish %q: %w", it.Dish.Key, err)
		}
		if !human {
			last, err := q.DishLastDate(ctx, id)
			if err != nil {
				return 0, fmt.Errorf("dish %q last date: %w", it.Dish.Key, err)
			}
			if date < last {
				continue
			}
		}
		n, err := q.UpdateDishName(ctx, dbq.UpdateDishNameParams{DisplayName: it.Dish.Name, ID: id})
		if err != nil {
			return 0, fmt.Errorf("rename dish %q: %w", it.Dish.Key, err)
		}
		if n > 0 {
			res = Renamed
		}
	}
	return res, nil
}

// dishID resolves a dish by alias (admin merges), then by key, creating it if
// new. An existing dish takes the tags (and, when found by key, the name) of
// this publication if the meal is not older than its last publication, so a
// correction to last week's menu does not undo today's allergen tags.
func dishID(ctx context.Context, q *dbq.Queries, d scraper.Dish, date string, now time.Time) (int64, error) {
	id, byAlias, err := findDish(ctx, q, d.Key)
	if err != nil {
		return 0, err
	}
	if id == 0 {
		id, err = q.InsertDish(ctx, dbq.InsertDishParams{NormKey: d.Key, DisplayName: d.Name, Tags: tagsJSON(d.Tags), CreatedAt: now})
		if err != nil {
			return 0, fmt.Errorf("insert dish %q: %w", d.Key, err)
		}
		return id, nil
	}
	last, err := q.DishLastDate(ctx, id)
	if err != nil {
		return 0, fmt.Errorf("dish %q last date: %w", d.Key, err)
	}
	if date < last {
		return id, nil
	}
	if err := q.UpdateDishTags(ctx, dbq.UpdateDishTagsParams{Tags: tagsJSON(d.Tags), ID: id}); err != nil {
		return 0, fmt.Errorf("update dish tags %q: %w", d.Key, err)
	}
	if !byAlias {
		if _, err := q.UpdateDishName(ctx, dbq.UpdateDishNameParams{DisplayName: d.Name, ID: id}); err != nil {
			return 0, fmt.Errorf("update dish name %q: %w", d.Key, err)
		}
	}
	return id, nil
}

// findDish looks a key up in dish_aliases, then in dishes. id is 0 when the
// dish does not exist yet.
func findDish(ctx context.Context, q *dbq.Queries, key string) (id int64, byAlias bool, err error) {
	id, err = q.DishIDByAlias(ctx, key)
	if err == nil {
		return id, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, fmt.Errorf("dish alias %q: %w", key, err)
	}
	id, err = q.DishIDByKey(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("dish %q: %w", key, err)
	}
	return id, false, nil
}

func tagsJSON(tags []string) string {
	if len(tags) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(tags) // []string never fails to marshal
	return string(b)
}
