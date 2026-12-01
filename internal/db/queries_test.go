package db

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/db/dbq"
)

func TestUpsertMealAndNotice(t *testing.T) {
	ctx := context.Background()
	conn := newTestDB(t)
	q := dbq.New(conn)
	lunch := dbq.UpsertMealParams{Date: "2026-11-30", Kind: "almoco"}
	mealNotice := func() string {
		t.Helper()
		m, err := q.GetMeal(ctx, dbq.GetMealParams{Date: "2026-11-30", Kind: "almoco"})
		if err != nil {
			t.Fatal(err)
		}
		return m.Notice
	}

	id1, err := q.UpsertMeal(ctx, lunch)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := q.UpsertMeal(ctx, lunch)
	if err != nil {
		t.Fatal(err)
	}
	if id1 != id2 {
		t.Errorf("UpsertMeal returned %d then %d, want the same id", id1, id2)
	}
	other, err := q.UpsertMeal(ctx, dbq.UpsertMealParams{Date: "2026-11-30", Kind: "jantar"})
	if err != nil {
		t.Fatal(err)
	}
	if other == id1 {
		t.Error("dinner got the lunch id")
	}

	meal, err := q.GetMeal(ctx, dbq.GetMealParams{Date: "2026-11-30", Kind: "almoco"})
	if err != nil {
		t.Fatal(err)
	}
	if meal.Notice != "" {
		t.Errorf("new meal notice = %q, want empty", meal.Notice)
	}
	if n, err := q.SetMealNotice(ctx, dbq.SetMealNoticeParams{ID: id1, Notice: "Não haverá almoço hoje."}); err != nil || n != 1 {
		t.Fatalf("SetMealNotice = %d, %v; want 1 row", n, err)
	}
	if n, err := q.SetMealNotice(ctx, dbq.SetMealNoticeParams{ID: 999, Notice: "x"}); err != nil || n != 0 {
		t.Errorf("SetMealNotice on an unknown meal = %d, %v; want 0 rows", n, err)
	}
	meal, err = q.GetMeal(ctx, dbq.GetMealParams{Date: "2026-11-30", Kind: "almoco"})
	if err != nil {
		t.Fatal(err)
	}
	if meal.Notice != "Não haverá almoço hoje." {
		t.Errorf("notice = %q", meal.Notice)
	}

	// A notice over the limit is cut, not rejected: a bad page must not abort the import.
	long := strings.Repeat("é", 2001)
	if _, err := q.SetMealNotice(ctx, dbq.SetMealNoticeParams{ID: id1, Notice: long}); err != nil {
		t.Fatal(err)
	}
	if got := mealNotice(); got != long[:len(long)-len("é")] {
		t.Errorf("long notice stored with %d characters, want 2000", len([]rune(got)))
	}
	// The CHECK still guards writes that bypass the query.
	if _, err := conn.Exec(`UPDATE meals SET notice = ? WHERE id = ?`, long, id1); err == nil || !strings.Contains(err.Error(), "CHECK") {
		t.Errorf("raw notice over 2000 characters: err = %v, want CHECK", err)
	}
}

func TestMenuVersionQueries(t *testing.T) {
	ctx := context.Background()
	conn := newTestDB(t)
	q := dbq.New(conn)
	mealID, err := q.UpsertMeal(ctx, dbq.UpsertMealParams{Date: "2026-11-30", Kind: "almoco"})
	if err != nil {
		t.Fatal(err)
	}

	// newVersion runs the three queries in one transaction, as callers must.
	newVersion := func(h byte) (int64, error) {
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return 0, err
		}
		defer tx.Rollback()
		qtx := q.WithTx(tx)
		no, err := qtx.NextVersionNo(ctx, mealID)
		if err != nil {
			return 0, err
		}
		if err := qtx.ClearCurrentVersion(ctx, mealID); err != nil {
			return 0, err
		}
		if _, err := qtx.InsertMenuVersion(ctx, dbq.InsertMenuVersionParams{
			MealID: mealID, VersionNo: no, ContentHash: hash(h), Source: "html", CreatedAt: now, LastSeenAt: now,
		}); err != nil {
			return 0, err
		}
		return no, tx.Commit()
	}

	if no, err := q.NextVersionNo(ctx, mealID); err != nil || no != 1 {
		t.Fatalf("NextVersionNo on an empty meal = %d, %v; want 1", no, err)
	}
	for i, h := range []byte{'a', 'b', 'c'} {
		no, err := newVersion(h)
		if err != nil {
			t.Fatal(err)
		}
		if no != int64(i+1) {
			t.Errorf("version %d got number %d", i+1, no)
		}
	}

	versions, err := q.ListMenuVersions(ctx, mealID)
	if err != nil {
		t.Fatal(err)
	}
	var current []int64
	for _, v := range versions {
		if v.IsCurrent == 1 {
			current = append(current, v.VersionNo)
		}
	}
	if diff := cmp.Diff([]int64{3}, current); diff != "" {
		t.Errorf("current versions (-want +got):\n%s", diff)
	}
	cur, err := q.CurrentMenuVersion(ctx, mealID)
	if err != nil {
		t.Fatal(err)
	}
	if cur.VersionNo != 3 || string(cur.ContentHash) != string(hash('c')) {
		t.Errorf("current = v%d %q, want v3 with hash c", cur.VersionNo, cur.ContentHash)
	}

	// Without clearing the current version first, the insert is rejected.
	_, err = q.InsertMenuVersion(ctx, dbq.InsertMenuVersionParams{
		MealID: mealID, VersionNo: 4, ContentHash: hash('d'), Source: "html", CreatedAt: now, LastSeenAt: now,
	})
	if err == nil || !strings.Contains(err.Error(), "UNIQUE") {
		t.Errorf("second current version: err = %v, want UNIQUE", err)
	}
	// A writer that computed the same number fails instead of duplicating it.
	if err := q.ClearCurrentVersion(ctx, mealID); err != nil {
		t.Fatal(err)
	}
	_, err = q.InsertMenuVersion(ctx, dbq.InsertMenuVersionParams{
		MealID: mealID, VersionNo: 3, ContentHash: hash('d'), Source: "html", CreatedAt: now, LastSeenAt: now,
	})
	if err == nil || !strings.Contains(err.Error(), "UNIQUE") {
		t.Errorf("repeated version number: err = %v, want UNIQUE", err)
	}
}

func TestMenuItemQueries(t *testing.T) {
	ctx := context.Background()
	conn := newTestDB(t)
	q := dbq.New(conn)
	mealID, err := q.UpsertMeal(ctx, dbq.UpsertMealParams{Date: "2026-11-30", Kind: "almoco"})
	if err != nil {
		t.Fatal(err)
	}
	vID, err := q.InsertMenuVersion(ctx, dbq.InsertMenuVersionParams{
		MealID: mealID, VersionNo: 1, ContentHash: hash('a'), Source: "html", CreatedAt: now, LastSeenAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	dishID, err := q.InsertDish(ctx, dbq.InsertDishParams{NormKey: "banana", DisplayName: "Banana", Tags: "[]", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := q.DishIDByKey(ctx, "banana"); err != nil || got != dishID {
		t.Errorf("DishIDByKey = %d, %v; want %d", got, err, dishID)
	}
	if _, err := q.DishIDByKey(ctx, "maca"); err != sql.ErrNoRows {
		t.Errorf("DishIDByKey of an unknown dish: err = %v, want sql.ErrNoRows", err)
	}
	for pos, comp := range []string{"sobremesa", "fruta"} {
		if err := q.InsertMenuItem(ctx, dbq.InsertMenuItemParams{
			MenuVersionID: vID, Component: comp, DishID: dishID, Position: int64(pos), Tags: "[]",
		}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := q.ListMenuItems(ctx, vID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, it.Component+" "+it.DisplayName)
	}
	if diff := cmp.Diff([]string{"sobremesa Banana", "fruta Banana"}, got); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
}

func TestMealNoticeMigrationDown(t *testing.T) {
	ctx := context.Background()
	conn := newTestDB(t)
	p, err := provider(conn)
	if err != nil {
		t.Fatal(err)
	}
	hasNotice := func() bool {
		var n int
		if err := conn.QueryRow(`SELECT count(*) FROM pragma_table_info('meals') WHERE name = 'notice'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	if !hasNotice() {
		t.Fatal("meals.notice missing after Up")
	}
	if _, err := p.DownTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if hasNotice() {
		t.Error("meals.notice still there after Down")
	}
	if _, err := p.UpTo(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if !hasNotice() {
		t.Error("meals.notice missing after Up again")
	}
}

func TestScrapeRunCancelledMigration(t *testing.T) {
	ctx := context.Background()
	conn := newTestDB(t)
	mustExec(t, conn, `INSERT INTO scrape_runs (started_at, source, url, status) VALUES (?, 'html', '/cardapio/2026-11-30', 'cancelled')`, now)
	if _, err := conn.Exec(`INSERT INTO scrape_runs (started_at, source, url, status) VALUES (?, 'html', '/x', 'paused')`, now); err == nil || !strings.Contains(err.Error(), "CHECK") {
		t.Errorf("unknown status: err = %v, want CHECK", err)
	}
	p, err := provider(conn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	var status, msg string
	if err := conn.QueryRow(`SELECT status, error FROM scrape_runs`).Scan(&status, &msg); err != nil {
		t.Fatal(err)
	}
	if status != "error" || msg != "cancelled" {
		t.Errorf("after Down: %s %q, want error \"cancelled\"", status, msg)
	}
	if _, err := p.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
}
