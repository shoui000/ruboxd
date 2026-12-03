package reviews

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/menus"
	"github.com/shoui000/ruboxd/internal/scraper"
)

func TestPromote(t *testing.T) {
	ctx := context.Background()
	f, leo, bia := pendingFixture(t)
	// v2 also has an unknown section, which a report cannot name.
	f.exec(`INSERT INTO menu_items (menu_version_id, component, section_title, dish_id, position, tags) VALUES (2, 'outro', 'Ceia', 1, 5, '["vegano"]')`)
	admin := dbq.User{ID: 1}

	if err := f.s.Promote(ctx, dbq.User{ID: 2}, leo); !errors.Is(err, accounts.ErrForbidden) {
		t.Errorf("a user promotes: %v", err)
	}
	if err := f.s.Promote(ctx, admin, 999); !errors.Is(err, ErrReviewNotFound) {
		t.Errorf("unknown review: %v", err)
	}
	// caio.r's report (frango) was invalidated: promoting it must not touch
	// the menu.
	caio := int64(f.count(`SELECT r.id FROM reviews r JOIN users u ON u.id = r.user_id WHERE u.username = 'caio.r'`))
	if err := f.s.Promote(ctx, admin, caio); !errors.Is(err, ErrNotPending) {
		t.Errorf("promoting an invalid review: %v", err)
	}
	if n := f.count(`SELECT COUNT(*) FROM menu_versions WHERE meal_id = 1`); n != 2 {
		t.Fatalf("refused promotions wrote versions: %d", n)
	}

	if err := f.s.Promote(ctx, admin, leo); err != nil {
		t.Fatal(err)
	}
	// A new current version from the report, by the admin.
	var vid int64
	if err := f.s.db.QueryRow(`SELECT id FROM menu_versions WHERE meal_id = 1 AND is_current = 1 AND source = 'report' AND created_by = 1 AND version_no = 3`).Scan(&vid); err != nil {
		t.Fatalf("no current report version: %v", err)
	}
	if n := f.count(`SELECT COUNT(*) FROM menu_items mi JOIN dishes d ON d.id = mi.dish_id WHERE mi.menu_version_id = ? AND
		((mi.component = 'prato_principal' AND d.id = 1) OR (mi.component = 'salada' AND d.id = 2) OR
		 (mi.component = 'suco' AND d.display_name = 'Caju') OR (mi.component = 'outro' AND mi.section_title = 'Ceia' AND mi.tags = '["vegano"]'))`, vid); n != 4 {
		t.Errorf("the promoted menu has %d of the 4 expected items", n)
	}
	// The review points at it, is valid, and every reported rating counts,
	// the new dish (caju) too.
	if n := f.count(`SELECT COUNT(*) FROM reviews WHERE id = ? AND menu_version_id = ? AND status = 'valid' AND moderated_by = 1`, leo, vid); n != 1 {
		t.Error("the review does not point at the promoted version as valid")
	}
	if n := f.count(`SELECT COUNT(*) FROM review_item_ratings WHERE review_id = ?`, leo); n != 3 {
		t.Errorf("%d dish ratings, want 3 (caju included)", n)
	}
	if f.count(`SELECT COUNT(*) FROM audit_log WHERE action = 'review.promote' AND target_id = ?`, leo) != 1 ||
		f.count(`SELECT COUNT(*) FROM audit_log WHERE action = 'menu.promote_report' AND target_type = 'menu_version' AND target_id = ?`, vid) != 1 {
		t.Error("the promotion is not in the audit log")
	}

	// Other reports stay pending, on the version they chose.
	if n := f.count(`SELECT COUNT(*) FROM reviews WHERE id = ? AND status = 'pending' AND menu_version_id = 2`, bia); n != 1 {
		t.Error("bia_m's review changed")
	}
	if err := f.s.Promote(ctx, admin, leo); !errors.Is(err, ErrNotPending) {
		t.Errorf("promoting twice: %v", err)
	}
	if n := f.count(`SELECT COUNT(*) FROM menu_versions WHERE meal_id = 1`); n != 3 {
		t.Errorf("promoting twice wrote a version: %d versions", n)
	}
}

func TestPromoteSameAsCurrent(t *testing.T) {
	// A report equal to the current menu (spelling aside) makes no version:
	// the review just points at the current one. The meal comes from the
	// menus store, so its version has a real content hash.
	ctx := context.Background()
	f := newFixture(t)
	menu := scraper.Menu{Date: "2026-12-01", Kind: scraper.Desjejum, Items: []scraper.Item{
		{Component: "pao", Dish: mustDish(t, "Pão francês")}, {Component: "fruta", Dish: mustDish(t, "Banana")},
	}}
	if _, err := menus.NewStore(f.s.db, f.clock).Save(ctx, menu, menus.SourceHTML, sql.NullInt64{}); err != nil {
		t.Fatal(err)
	}
	var mealID, versionID int64
	if err := f.s.db.QueryRow(`SELECT m.id, v.id FROM meals m JOIN menu_versions v ON v.meal_id = m.id WHERE m.date = '2026-12-01' AND m.kind = 'desjejum'`).Scan(&mealID, &versionID); err != nil {
		t.Fatal(err)
	}
	id, err := f.s.Save(ctx, 2, mealID, Input{VersionID: versionID, RatingX2: 5, Different: true, Served: []ServedItem{
		{Component: "pao", Text: "PÃO FRANCES"}, {Component: "fruta", Text: "banana", RatingX2: 9},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.Promote(ctx, dbq.User{ID: 1}, id); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT COUNT(*) FROM menu_versions WHERE meal_id = ?`, mealID); n != 1 {
		t.Errorf("%d versions, want the same 1", n)
	}
	if n := f.count(`SELECT COUNT(*) FROM reviews WHERE id = ? AND menu_version_id = ? AND status = 'valid'`, id, versionID); n != 1 {
		t.Error("the review does not point at the current version")
	}
	if n := f.count(`SELECT COUNT(*) FROM review_item_ratings WHERE review_id = ? AND component = 'fruta'`, id); n != 1 {
		t.Error("the banana rating does not count")
	}
}

func mustDish(t *testing.T, raw string) scraper.Dish {
	t.Helper()
	d, ok := scraper.ParseDish(raw)
	if !ok {
		t.Fatalf("ParseDish(%q)", raw)
	}
	return d
}
