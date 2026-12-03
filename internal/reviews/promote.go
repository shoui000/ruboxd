package reviews

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/menus"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// Promote makes what pending review id reported the official menu of its
// meal (a version with source "report", SPEC §3.4, §4) and validates the
// review against it: the reported dishes the site did not know become
// dishes, and all reported ratings count.
//
// The new version is written first, in its own transaction; if another
// admin decided the review in between, the version stays and Promote
// returns ErrNotPending.
func (s *Store) Promote(ctx context.Context, actor dbq.User, id int64) error {
	q := dbq.New(s.db)
	a, err := q.GetUserByID(ctx, actor.ID)
	if err != nil {
		return fmt.Errorf("promote review %d: actor: %w", id, err)
	}
	if a.Role != accounts.RoleAdmin || a.BannedAt.Valid {
		return accounts.ErrForbidden
	}
	r, err := q.GetReviewForModeration(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrReviewNotFound
	}
	if err != nil {
		return fmt.Errorf("promote review %d: %w", id, err)
	}
	if r.Status != "pending" {
		return ErrNotPending
	}
	menu, err := reportedMenu(ctx, q, id, r)
	if err != nil {
		return fmt.Errorf("promote review %d: %w", id, err)
	}
	if _, err := menus.NewStore(s.db, s.clock).Save(ctx, menu, menus.SourceReport, sql.NullInt64{Int64: a.ID, Valid: true}); err != nil {
		return fmt.Errorf("promote review %d: %w", id, err)
	}

	return s.moderate(ctx, actor, id, "", "review.promote", func(q *dbq.Queries, r dbq.GetReviewForModerationRow) (bool, error) {
		if r.Status != "pending" {
			return false, ErrNotPending
		}
		cur, err := q.CurrentMenuVersion(ctx, r.MealID)
		if err != nil {
			return false, fmt.Errorf("current version: %w", err)
		}
		if err := q.SetReviewVersion(ctx, dbq.SetReviewVersionParams{ID: id, MenuVersionID: cur.ID}); err != nil {
			return false, err
		}
		if err := ratingsFromReport(ctx, q, id); err != nil {
			return false, err
		}
		// The menu change gets its own entry: which version became official.
		data, err := json.Marshal(struct {
			ReviewID int64 `json:"review_id"`
		}{id})
		if err != nil {
			return false, err
		}
		err = q.InsertAuditLog(ctx, dbq.InsertAuditLogParams{
			ActorID: actor.ID, Action: "menu.promote_report", TargetType: "menu_version",
			TargetID: sql.NullInt64{Int64: cur.ID, Valid: true}, Data: string(data), CreatedAt: s.clock.Now().UTC(),
		})
		if err != nil {
			return false, err
		}
		return true, q.SetReviewModerated(ctx, s.decision(id, "valid", actor))
	})
}

// reportedMenu is the menu review id reported: its dishes, plus the unknown
// sections of the chosen version, which a report cannot name.
func reportedMenu(ctx context.Context, q *dbq.Queries, id int64, r dbq.GetReviewForModerationRow) (scraper.Menu, error) {
	m := scraper.Menu{Date: r.Date, Kind: scraper.Kind(r.Kind)}
	served, err := servedOf(ctx, q, id)
	if err != nil {
		return m, err
	}
	for _, it := range served {
		if d, ok := scraper.ParseDish(it.Text); ok {
			m.Items = append(m.Items, scraper.Item{Component: it.Component, Dish: d})
		}
	}
	versionID, err := q.GetReviewVersion(ctx, id)
	if err != nil {
		return m, err
	}
	items, err := q.ListMenuItems(ctx, versionID)
	if err != nil {
		return m, err
	}
	for _, it := range items {
		if scraper.IsComponent(it.Component) {
			continue
		}
		var tags []string
		if err := json.Unmarshal([]byte(it.Tags), &tags); err != nil {
			return m, fmt.Errorf("tags of dish %d: %w", it.DishID, err)
		}
		m.Items = append(m.Items, scraper.Item{
			Component: it.Component, SectionTitle: it.SectionTitle.String,
			Dish: scraper.Dish{Name: it.DisplayName, Key: scraper.NormKey(it.DisplayName), Tags: tags},
		})
	}
	return m, nil
}
