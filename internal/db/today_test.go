package db

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/db/dbq"
)

// seedDay builds 2026-11-30:
//   - lunch: v1 (rss, replaced) and v2 (html, current) with rice and fish;
//     valid reviews 8 and 5, plus a pending 10 and an invalid 1 that must
//     not count;
//   - dinner: cancelled, only a notice and no version;
//   - breakfast of the next day, which must not show up.
//
// The rice also has a rating from another day's meal, so its average spans
// meals.
func seedDay(t *testing.T, conn *sql.DB) {
	t.Helper()
	mustExec(t, conn, `INSERT INTO users (id, username, password_hash, role, created_at) VALUES
		(1, 'ana.l', 'x', 'admin', ?), (2, 'leo_ec', 'x', 'user', ?), (3, 'bia_m', 'x', 'user', ?), (4, 'caio', 'x', 'user', ?)`,
		now, now, now, now)
	mustExec(t, conn, `INSERT INTO dishes (id, norm_key, display_name, created_at) VALUES
		(1, 'arroz', 'Arroz', ?), (2, 'peixe', 'Peixe', ?), (3, 'frango', 'Frango', ?)`, now, now, now)
	mustExec(t, conn, `INSERT INTO meals (id, date, kind, notice) VALUES
		(1, '2026-11-30', 'almoco', ''),
		(2, '2026-11-30', 'jantar', 'Não haverá jantar.'),
		(3, '2026-12-01', 'desjejum', ''),
		(4, '2026-11-29', 'almoco', '')`)

	v1 := now.Add(-2 * time.Hour)
	v2 := now
	mustExec(t, conn, `INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES
		(1, 1, 1, ?, 'rss',  ?, ?, 0),
		(2, 1, 2, ?, 'html', ?, ?, 1),
		(3, 4, 1, ?, 'html', ?, ?, 1)`,
		hash('a'), v1, v1, hash('b'), v2, v2, hash('c'), v1, v1)
	mustExec(t, conn, `INSERT INTO menu_items (menu_version_id, component, dish_id, position, tags) VALUES
		(1, 'prato_principal', 3, 0, '[]'),
		(2, 'prato_principal', 2, 0, '[]'),
		(2, 'guarnicao', 1, 1, '["vegano"]'),
		(3, 'guarnicao', 1, 0, '[]')`)

	mustExec(t, conn, `INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, status, created_at, updated_at) VALUES
		(1, 1, 1, 2, 8,  'valid',   ?, ?),
		(2, 2, 1, 2, 5,  'valid',   ?, ?),
		(3, 3, 1, 2, 10, 'pending', ?, ?),
		(4, 4, 1, 1, 1,  'invalid', ?, ?),
		(5, 1, 4, 3, 6,  'valid',   ?, ?)`,
		now, now, now, now, now, now, now, now, now, now)
	mustExec(t, conn, `INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES
		(1, 'guarnicao', 1, 10),
		(1, 'prato_principal', 2, 4),
		(2, 'guarnicao', 1, 6),
		(3, 'guarnicao', 1, 1),
		(4, 'prato_principal', 3, 1),
		(5, 'guarnicao', 1, 8)`)
}

func TestListDayMeals(t *testing.T) {
	conn := newTestDB(t)
	seedDay(t, conn)
	got, err := dbq.New(conn).ListDayMeals(context.Background(), "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	want := []dbq.ListDayMealsRow{
		{
			ID: 1, Kind: "almoco",
			VersionID:        sql.NullInt64{Int64: 2, Valid: true},
			VersionNo:        sql.NullInt64{Int64: 2, Valid: true},
			VersionCreatedAt: sql.NullTime{Time: now, Valid: true},
			ReviewCount:      2,                                          // pending and invalid do not count
			ReviewTotal:      4,                                          // every review, for "Ver todas"
			AvgRatingX2:      sql.NullFloat64{Float64: 6.5, Valid: true}, // (8 + 5) / 2
		},
		{ID: 2, Kind: "jantar", Notice: "Não haverá jantar."}, // no version, no reviews
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("ListDayMeals mismatch (-want +got):\n%s", diff)
	}

	empty, err := dbq.New(conn).ListDayMeals(context.Background(), "2026-12-25")
	if err != nil || len(empty) != 0 {
		t.Errorf("day without meals = %v, %v; want no rows", empty, err)
	}
}

func TestListMenuItemsWithRatings(t *testing.T) {
	conn := newTestDB(t)
	seedDay(t, conn)
	got, err := dbq.New(conn).ListMenuItemsWithRatings(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []dbq.ListMenuItemsWithRatingsRow{
		{
			Component: "prato_principal", Position: 0, Tags: "[]", DishID: 2, DisplayName: "Peixe",
			RatingCount: 1, AvgRatingX2: sql.NullFloat64{Float64: 4, Valid: true},
		},
		{
			// Valid ratings from this meal (10, 6) and from the day before (8);
			// the pending 1 does not count.
			Component: "guarnicao", Position: 1, Tags: `["vegano"]`, DishID: 1, DisplayName: "Arroz",
			RatingCount: 3, AvgRatingX2: sql.NullFloat64{Float64: 8, Valid: true},
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("ListMenuItemsWithRatings mismatch (-want +got):\n%s", diff)
	}

	// The replaced version keeps its own items; its dish has only an invalid rating.
	old, err := dbq.New(conn).ListMenuItemsWithRatings(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(old) != 1 || old[0].DisplayName != "Frango" || old[0].RatingCount != 0 || old[0].AvgRatingX2.Valid {
		t.Errorf("old version items = %+v, want Frango with no valid rating", old)
	}
}
