package db

import (
	"database/sql"
	"strings"
	"testing"
)

// seedMeal inserts users, one dish, one lunch with a current version and one review by user 2.
func seedMeal(t *testing.T, conn *sql.DB) {
	t.Helper()
	seedUsers(t, conn)
	mustExec(t, conn, `INSERT INTO dishes (id, norm_key, display_name, created_at) VALUES (1, 'banana', 'Banana', ?)`, now)
	mustExec(t, conn, `INSERT INTO meals (id, date, kind) VALUES (1, '2026-11-30', 'almoco')`)
	mustExec(t, conn, `INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (1, 1, 1, ?, 'rss', ?, ?, 1)`, hash('a'), now, now)
	mustExec(t, conn, `INSERT INTO menu_items (menu_version_id, component, dish_id, position) VALUES (1, 'sobremesa', 1, 0)`)
	mustExec(t, conn, `INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (1, 2, 1, 1, 7, ?, ?)`, now, now)
}

func TestMenuAndReviewConstraints(t *testing.T) {
	tests := []struct {
		name    string
		query   string
		args    []any
		wantErr string
	}{
		{"meal kind", `INSERT INTO meals (date, kind) VALUES ('2026-12-01', 'lanche')`, nil, "CHECK"},
		{"meal date format", `INSERT INTO meals (date, kind) VALUES ('01/12/2026', 'jantar')`, nil, "CHECK"},
		{"one meal per date and kind", `INSERT INTO meals (date, kind) VALUES ('2026-11-30', 'almoco')`, nil, "UNIQUE"},
		{"only one current menu version", `INSERT INTO menu_versions (meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (1, 2, ?, 'html', ?, ?, 1)`, []any{hash('b'), now, now}, "UNIQUE"},
		{"menu version source", `INSERT INTO menu_versions (meal_id, version_no, content_hash, source, created_at, last_seen_at) VALUES (1, 2, ?, 'email', ?, ?)`, []any{hash('b'), now, now}, "CHECK"},
		{"menu component", `INSERT INTO menu_items (menu_version_id, component, dish_id, position) VALUES (1, 'lasanha', 1, 1)`, nil, "CHECK"},
		{"rating below half a star", `UPDATE reviews SET rating_x2 = 0 WHERE id = 1`, nil, "CHECK"},
		{"rating above five stars", `UPDATE reviews SET rating_x2 = 11 WHERE id = 1`, nil, "CHECK"},
		{"comment limited to 2000 characters", `UPDATE reviews SET comment = ? WHERE id = 1`, []any{strings.Repeat("a", 2001)}, "CHECK"},
		{"one review per user per meal", `INSERT INTO reviews (user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (2, 1, 1, 5, ?, ?)`, []any{now, now}, "UNIQUE"},
		{"review status", `UPDATE reviews SET status = 'deleted' WHERE id = 1`, nil, "CHECK"},
		{"foreign keys are enforced", `INSERT INTO review_likes (review_id, user_id, created_at) VALUES (1, 99, ?)`, []any{now}, "FOREIGN KEY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := newTestDB(t)
			seedMeal(t, conn)
			_, err := conn.Exec(tt.query, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want a %s constraint error", err, tt.wantErr)
			}
		})
	}
}

func TestValidRowsAreAccepted(t *testing.T) {
	conn := newTestDB(t)
	seedMeal(t, conn)
	mustExec(t, conn, `UPDATE reviews SET rating_x2 = 1 WHERE id = 1`)
	mustExec(t, conn, `UPDATE reviews SET rating_x2 = 10, comment = ? WHERE id = 1`, strings.Repeat("á", 2000))
	mustExec(t, conn, `INSERT INTO menu_items (menu_version_id, component, section_title, dish_id, position) VALUES (1, 'outro', 'Ceia de Natal', 1, 1)`)
	// Moving the "current" flag inside one transaction keeps the invariant.
	tx, err := conn.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE menu_versions SET is_current = 0 WHERE meal_id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO menu_versions (meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (1, 2, ?, 'html', ?, ?, 1)`, hash('b'), now, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestDeletingReviewCascades(t *testing.T) {
	conn := newTestDB(t)
	seedMeal(t, conn)
	mustExec(t, conn, `INSERT INTO review_likes (review_id, user_id, created_at) VALUES (1, 1, ?)`, now)
	mustExec(t, conn, `INSERT INTO review_companions (review_id, user_id) VALUES (1, 1)`)
	mustExec(t, conn, `INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES (1, 'sobremesa', 1, 4)`)
	mustExec(t, conn, `INSERT INTO review_photos (review_id, storage_key, thumb_key, width, height, bytes, created_at) VALUES (1, 'ab/cd/k1', 'ab/cd/k1_t', 1600, 1200, 300000, ?)`, now)
	mustExec(t, conn, `DELETE FROM reviews WHERE id = 1`)

	for _, table := range []string{"review_likes", "review_companions", "review_item_ratings", "review_photos"} {
		var n int
		if err := conn.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s still has %d rows after deleting the review", table, n)
		}
	}
}
