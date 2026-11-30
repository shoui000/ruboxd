package menus

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/scraper"
)

var t0 = time.Date(2026, 11, 30, 13, 0, 0, 0, time.UTC)

func newStore(t *testing.T) (*Store, *sql.DB, *clock.Fake) {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	fc := clock.NewFake(t0)
	return NewStore(conn, fc), conn, fc
}

func lunch(dishes ...string) scraper.Menu {
	m := scraper.Menu{Date: "2026-11-30", Kind: scraper.Almoco}
	for _, d := range dishes {
		m.Items = append(m.Items, scraper.Item{Component: "prato_principal", Dish: scraper.ParseDish(d)})
	}
	return m
}

func mustSave(t *testing.T, s *Store, m scraper.Menu, src Source, want Result) {
	t.Helper()
	got, err := s.Save(context.Background(), m, src)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("Save = %d, want %d", got, want)
	}
}

type version struct {
	No      int64
	Source  string
	Current bool
	Seen    time.Time
}

func versions(t *testing.T, conn *sql.DB) []version {
	t.Helper()
	q := dbq.New(conn)
	meal, err := q.GetMeal(context.Background(), dbq.GetMealParams{Date: "2026-11-30", Kind: "almoco"})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := q.ListMenuVersions(context.Background(), meal.ID)
	if err != nil {
		t.Fatal(err)
	}
	var out []version
	for _, r := range rows {
		out = append(out, version{r.VersionNo, r.Source, r.IsCurrent == 1, r.LastSeenAt.UTC()})
	}
	return out
}

func TestSaveVersioning(t *testing.T) {
	s, conn, fc := newStore(t)

	mustSave(t, s, lunch("Peixe Empanado"), SourceRSS, NewVersion)
	fc.Advance(15 * time.Minute)
	// Same content, cosmetic differences only: no new version, last_seen_at moves.
	mustSave(t, s, lunch("peixe  empanado"), SourceHTML, Unchanged)
	fc.Advance(15 * time.Minute)
	// Menu swapped mid-lunch: version 2 becomes current, version 1 is kept.
	mustSave(t, s, lunch("Frango Grelhado"), SourceHTML, NewVersion)
	fc.Advance(15 * time.Minute)
	// Back to the first menu: compared with the current version only (SPEC §3.4).
	mustSave(t, s, lunch("Peixe Empanado"), SourceHTML, NewVersion)

	want := []version{
		{1, "rss", false, t0.Add(15 * time.Minute)},
		{2, "html", false, t0.Add(30 * time.Minute)},
		{3, "html", true, t0.Add(45 * time.Minute)},
	}
	if diff := cmp.Diff(want, versions(t, conn)); diff != "" {
		t.Errorf("versions (-want +got):\n%s", diff)
	}
}

func TestSaveItemsAndDishes(t *testing.T) {
	s, conn, _ := newStore(t)
	ctx := context.Background()
	q := dbq.New(conn)

	m := scraper.Menu{Date: "2026-11-30", Kind: scraper.Almoco, Items: []scraper.Item{
		{Component: "opcao", Dish: scraper.ParseDish("Grão-de-bico ao Curry (não contém glúten)***")},
		{Component: "outro", SectionTitle: "Ceia de Natal", Dish: scraper.ParseDish("Rabanada")},
	}}
	mustSave(t, s, m, SourceHTML, NewVersion)

	meal, err := q.GetMeal(ctx, dbq.GetMealParams{Date: "2026-11-30", Kind: "almoco"})
	if err != nil {
		t.Fatal(err)
	}
	cur, err := q.CurrentMenuVersion(ctx, meal.ID)
	if err != nil {
		t.Fatal(err)
	}
	items, err := q.ListMenuItems(ctx, cur.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []dbq.ListMenuItemsRow{
		{Component: "opcao", Position: 0, Tags: `["não contém glúten","vegano"]`, DishID: 1, DisplayName: "Grão-de-bico ao Curry"},
		{Component: "outro", SectionTitle: sql.NullString{String: "Ceia de Natal", Valid: true}, Position: 1, Tags: "[]", DishID: 2, DisplayName: "Rabanada"},
	}
	if diff := cmp.Diff(want, items); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}

	// The dinner reuses the same dish row instead of creating a duplicate.
	dinner := scraper.Menu{Date: "2026-11-30", Kind: scraper.Jantar, Items: []scraper.Item{
		{Component: "opcao", Dish: scraper.ParseDish("GRAO-DE-BICO AO CURRY")},
	}}
	mustSave(t, s, dinner, SourceHTML, NewVersion)
	var dishes int
	if err := conn.QueryRow(`SELECT count(*) FROM dishes`).Scan(&dishes); err != nil {
		t.Fatal(err)
	}
	if dishes != 2 {
		t.Errorf("dishes = %d, want 2", dishes)
	}
}

func TestSaveUsesDishAlias(t *testing.T) {
	s, conn, _ := newStore(t)
	mustSave(t, s, lunch("Frango Grelhado"), SourceRSS, NewVersion)
	// An admin merged "Filé de frango grelhado" into "Frango Grelhado" (dish 1).
	if _, err := conn.Exec(`INSERT INTO dish_aliases (norm_key, dish_id) VALUES ('file de frango grelhado', 1)`); err != nil {
		t.Fatal(err)
	}
	mustSave(t, s, scraper.Menu{Date: "2026-12-01", Kind: scraper.Almoco, Items: []scraper.Item{
		{Component: "prato_principal", Dish: scraper.ParseDish("Filé de Frango Grelhado")},
	}}, SourceRSS, NewVersion)

	var dishID int64
	if err := conn.QueryRow(`SELECT mi.dish_id FROM menu_items mi JOIN menu_versions v ON v.id = mi.menu_version_id JOIN meals m ON m.id = v.meal_id WHERE m.date = '2026-12-01'`).Scan(&dishID); err != nil {
		t.Fatal(err)
	}
	if dishID != 1 {
		t.Errorf("aliased dish saved as %d, want 1", dishID)
	}
}

func TestSaveNotice(t *testing.T) {
	s, conn, _ := newStore(t)
	ctx := context.Background()
	q := dbq.New(conn)

	cancelled := scraper.Menu{Date: "2026-11-30", Kind: scraper.Almoco, Notice: "Não haverá almoço hoje."}
	mustSave(t, s, cancelled, SourceHTML, NoticeOnly)
	meal, err := q.GetMeal(ctx, dbq.GetMealParams{Date: "2026-11-30", Kind: "almoco"})
	if err != nil {
		t.Fatal(err)
	}
	if meal.Notice != cancelled.Notice {
		t.Errorf("notice = %q", meal.Notice)
	}
	if _, err := q.CurrentMenuVersion(ctx, meal.ID); err != sql.ErrNoRows {
		t.Errorf("a version was created for a meal without dishes: %v", err)
	}

	// A menu published later clears the notice; a later empty page keeps the version.
	mustSave(t, s, lunch("Lasanha"), SourceHTML, NewVersion)
	mustSave(t, s, scraper.Menu{Date: "2026-11-30", Kind: scraper.Almoco}, SourceHTML, NoticeOnly)
	if got := versions(t, conn); len(got) != 1 || !got[0].Current {
		t.Errorf("versions after an empty page: %+v", got)
	}
	meal, _ = q.GetMeal(ctx, dbq.GetMealParams{Date: "2026-11-30", Kind: "almoco"})
	if meal.Notice != "" {
		t.Errorf("notice not cleared: %q", meal.Notice)
	}
}

func TestSaveRejectsInvalidInput(t *testing.T) {
	s, conn, _ := newStore(t)
	tests := []struct {
		name string
		menu scraper.Menu
	}{
		{"bad date", scraper.Menu{Date: "30/11/2026", Kind: scraper.Almoco, Items: lunch("Arroz").Items}},
		{"bad kind", scraper.Menu{Date: "2026-11-30", Kind: "lanche", Items: lunch("Arroz").Items}},
		{"bad component", scraper.Menu{Date: "2026-11-30", Kind: scraper.Almoco, Items: []scraper.Item{{Component: "lasanha", Dish: scraper.ParseDish("Arroz")}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := s.Save(context.Background(), tt.menu, SourceHTML); err == nil {
				t.Fatal("Save: expected an error")
			}
		})
	}
	// Failed saves roll back completely.
	var n int
	if err := conn.QueryRow(`SELECT (SELECT count(*) FROM meals) + (SELECT count(*) FROM dishes) + (SELECT count(*) FROM menu_versions)`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d rows left behind by failed saves", n)
	}
}
