package menus

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// Merge errors.
var (
	ErrDishNotFound = errors.New("dish does not exist")
	ErrSameDish     = errors.New("cannot merge a dish into itself")
)

// MergeDishes absorbs dish gone into dish keep (SPEC §2, §3.5): menus,
// ratings and reports that named gone name keep; gone's key (and its
// aliases) become aliases of keep, so the scraper finds keep from now on;
// and the menu versions that had gone are hashed again, so reading the same
// menu again is Unchanged instead of a new version (issue #32). actorID is
// the admin, for the audit log. All in one transaction.
func (s *Store) MergeDishes(ctx context.Context, actorID, keep, gone int64) error {
	if keep == gone {
		return ErrSameDish
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("merge dish %d into %d: %w", gone, keep, err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)
	if err := s.merge(ctx, q, actorID, keep, gone); err != nil {
		return fmt.Errorf("merge dish %d into %d: %w", gone, keep, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("merge dish %d into %d: commit: %w", gone, keep, err)
	}
	return nil
}

func (s *Store) merge(ctx context.Context, q *dbq.Queries, actorID, keep, gone int64) error {
	kept, err := q.GetDish(ctx, keep)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrDishNotFound
	}
	if err != nil {
		return err
	}
	absorbed, err := q.GetDish(ctx, gone)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrDishNotFound
	}
	if err != nil {
		return err
	}
	versions, err := q.ListVersionsWithDish(ctx, gone)
	if err != nil {
		return err
	}
	ids := dbq.MoveMenuItemsParams{Keep: keep, Gone: gone}
	if err := q.MoveMenuItems(ctx, ids); err != nil {
		return fmt.Errorf("menu items: %w", err)
	}
	clashes, err := q.ListClashingRatings(ctx, dbq.ListClashingRatingsParams{Keep: keep, Gone: gone})
	if err != nil {
		return fmt.Errorf("ratings: %w", err)
	}
	for _, c := range clashes {
		if err := q.DeleteRating(ctx, dbq.DeleteRatingParams{ReviewID: c.ReviewID, Component: c.Component, DishID: gone}); err != nil {
			return fmt.Errorf("ratings: %w", err)
		}
	}
	if err := q.MoveRatings(ctx, dbq.MoveRatingsParams{Keep: keep, Gone: gone}); err != nil {
		return fmt.Errorf("ratings: %w", err)
	}
	if err := q.MoveServedItems(ctx, dbq.MoveServedItemsParams{Keep: sql.NullInt64{Int64: keep, Valid: true}, Gone: sql.NullInt64{Int64: gone, Valid: true}}); err != nil {
		return fmt.Errorf("reports: %w", err)
	}
	if err := q.MoveAliases(ctx, dbq.MoveAliasesParams{Keep: keep, Gone: gone}); err != nil {
		return fmt.Errorf("aliases: %w", err)
	}
	if err := q.DeleteDish(ctx, gone); err != nil {
		return fmt.Errorf("delete dish: %w", err)
	}
	// The key goes free with the dish deleted; now it can be an alias.
	if err := q.InsertAlias(ctx, dbq.InsertAliasParams{NormKey: absorbed.NormKey, DishID: keep, DisplayName: absorbed.DisplayName}); err != nil {
		return fmt.Errorf("alias: %w", err)
	}
	for _, v := range versions {
		if err := rehash(ctx, q, v); err != nil {
			return fmt.Errorf("version %d: %w", v, err)
		}
	}
	data, err := json.Marshal(struct {
		Kept     string `json:"kept"`
		Absorbed string `json:"absorbed"`
		Versions int    `json:"versions"`
	}{kept.DisplayName, absorbed.DisplayName, len(versions)})
	if err != nil {
		return err
	}
	return q.InsertAuditLog(ctx, dbq.InsertAuditLogParams{
		ActorID: actorID, Action: "dish.merge", TargetType: "dish",
		TargetID: sql.NullInt64{Int64: keep, Valid: true}, Data: string(data), CreatedAt: s.clock.Now().UTC(),
	})
}

// rehash recomputes the content hash of a version from its items, with each
// dish's current key: the hash a new reading of that menu gets.
func rehash(ctx context.Context, q *dbq.Queries, versionID int64) error {
	rows, err := q.ListVersionItemKeys(ctx, versionID)
	if err != nil {
		return err
	}
	items := make([]scraper.Item, 0, len(rows))
	for _, r := range rows {
		var tags []string
		if err := json.Unmarshal([]byte(r.Tags), &tags); err != nil {
			return fmt.Errorf("tags: %w", err)
		}
		items = append(items, scraper.Item{Component: r.Component, SectionTitle: r.SectionTitle.String, Dish: scraper.Dish{Key: r.NormKey, Tags: tags}})
	}
	h := scraper.Hash(items)
	return q.SetVersionHash(ctx, dbq.SetVersionHashParams{ContentHash: h[:], ID: versionID})
}

// DishRef is a dish in the admin's list.
type DishRef struct {
	ID   int64
	Name string
	Uses int64 // menu items that name it
}

// Dishes lists every dish by name, for choosing what to merge.
func (s *Store) Dishes(ctx context.Context) ([]DishRef, error) {
	rows, err := dbq.New(s.db).ListDishesForAdmin(ctx)
	if err != nil {
		return nil, fmt.Errorf("dishes: %w", err)
	}
	out := make([]DishRef, 0, len(rows))
	for _, r := range rows {
		out = append(out, DishRef{ID: r.ID, Name: r.DisplayName, Uses: r.Uses})
	}
	return out, nil
}

// SaveByAdmin saves a menu an admin wrote (source admin, SPEC §3.4) and
// records it in the audit log with what happened.
func (s *Store) SaveByAdmin(ctx context.Context, m scraper.Menu, adminID int64) (Result, error) {
	res, err := s.Save(ctx, m, SourceAdmin, sql.NullInt64{Int64: adminID, Valid: true})
	if err != nil {
		return 0, err
	}
	data, err := json.Marshal(struct {
		Date   string `json:"date"`
		Kind   string `json:"kind"`
		Items  int    `json:"items"`
		Result int    `json:"result"`
	}{m.Date, string(m.Kind), len(m.Items), int(res)})
	if err != nil {
		return 0, err
	}
	err = dbq.New(s.db).InsertAuditLog(ctx, dbq.InsertAuditLogParams{
		ActorID: adminID, Action: "menu.edit", TargetType: "meal", Data: string(data), CreatedAt: s.clock.Now().UTC(),
	})
	if err != nil {
		return 0, fmt.Errorf("save menu %s %s: audit: %w", m.Date, m.Kind, err)
	}
	return res, nil
}
