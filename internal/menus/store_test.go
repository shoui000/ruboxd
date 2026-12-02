package menus

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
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

func dish(raw string) scraper.Dish {
	d, ok := scraper.ParseDish(raw)
	if !ok {
		panic("test dish with empty name: " + raw)
	}
	return d
}

func lunch(dishes ...string) scraper.Menu {
	m := scraper.Menu{Date: "2026-11-30", Kind: scraper.Almoco}
	for _, d := range dishes {
		m.Items = append(m.Items, scraper.Item{Component: "prato_principal", Dish: dish(d)})
	}
	return m
}

// noAuthor is the author of scraper versions; admin is user 1.
var (
	noAuthor = sql.NullInt64{}
	admin    = sql.NullInt64{Int64: 1, Valid: true}
)

func author(src Source) sql.NullInt64 {
	if src == SourceAdmin || src == SourceReport {
		return admin
	}
	return noAuthor
}

func mustSave(t *testing.T, s *Store, m scraper.Menu, src Source, want Result) {
	t.Helper()
	got, err := s.Save(context.Background(), m, src, author(src))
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
		{Component: "opcao", Dish: dish("Grão-de-bico ao Curry (não contém glúten)***")},
		{Component: "outro", SectionTitle: "Ceia de Natal", Dish: dish("Rabanada")},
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
		{Component: "opcao", Dish: dish("GRAO-DE-BICO AO CURRY")},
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
		{Component: "prato_principal", Dish: dish("Filé de Frango Grelhado")},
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

	// An empty page (blank body for a moment) keeps the notice.
	mustSave(t, s, scraper.Menu{Date: "2026-11-30", Kind: scraper.Almoco}, SourceHTML, Empty)
	if got := notice(t, q); got != cancelled.Notice {
		t.Errorf("notice after an empty page = %q, want it kept", got)
	}

	// A menu published later clears the notice; a later empty page keeps the version.
	mustSave(t, s, lunch("Lasanha"), SourceHTML, NewVersion)
	mustSave(t, s, scraper.Menu{Date: "2026-11-30", Kind: scraper.Almoco}, SourceHTML, Empty)
	if got := versions(t, conn); len(got) != 1 || !got[0].Current {
		t.Errorf("versions after an empty page: %+v", got)
	}
	if got := notice(t, q); got != "" {
		t.Errorf("notice not cleared: %q", got)
	}

	// The page cancels the meal again; a stale RSS item with the menu must not clear it.
	mustSave(t, s, scraper.Menu{Date: "2026-11-30", Kind: scraper.Almoco, Notice: "Cancelado."}, SourceHTML, NoticeOnly)
	mustSave(t, s, lunch("Lasanha"), SourceRSS, Unchanged)
	if got := notice(t, q); got != "Cancelado." {
		t.Errorf("RSS changed the notice to %q", got)
	}
}

func notice(t *testing.T, q *dbq.Queries) string {
	t.Helper()
	meal, err := q.GetMeal(context.Background(), dbq.GetMealParams{Date: "2026-11-30", Kind: "almoco"})
	if err != nil {
		t.Fatal(err)
	}
	return meal.Notice
}

// TestSaveSourcePriority: rss < html < admin/report (SPEC §3.4).
func TestSaveSourcePriority(t *testing.T) {
	type step struct {
		dish string
		src  Source
		want Result
	}
	tests := []struct {
		name  string
		steps []step
		want  []version // Seen is ignored
	}{
		{
			name: "scraper does not undo an admin correction",
			steps: []step{
				{"Peixe", SourceHTML, NewVersion},
				{"Frango", SourceAdmin, NewVersion},
				{"Peixe", SourceHTML, Superseded},
				{"Peixe", SourceRSS, Superseded},
			},
			want: []version{{No: 1, Source: "html"}, {No: 2, Source: "admin", Current: true}},
		},
		{
			name: "scraper does not undo a promoted report",
			steps: []step{
				{"Peixe", SourceHTML, NewVersion},
				{"Frango", SourceReport, NewVersion},
				{"Peixe", SourceHTML, Superseded},
			},
			want: []version{{No: 1, Source: "html"}, {No: 2, Source: "report", Current: true}},
		},
		{
			name: "stale RSS and fresh HTML do not flip-flop",
			steps: []step{
				{"Peixe", SourceRSS, NewVersion},
				{"Frango", SourceHTML, NewVersion},
				{"Peixe", SourceRSS, Superseded},
				{"Frango", SourceHTML, Unchanged},
				{"Peixe", SourceRSS, Superseded},
			},
			want: []version{{No: 1, Source: "rss"}, {No: 2, Source: "html", Current: true}},
		},
		{
			name: "RSS replaces RSS and HTML replaces HTML",
			steps: []step{
				{"Peixe", SourceRSS, NewVersion},
				{"Frango", SourceRSS, NewVersion},
				{"Carne", SourceHTML, NewVersion},
				{"Ovo", SourceHTML, NewVersion},
			},
			want: []version{{No: 1, Source: "rss"}, {No: 2, Source: "rss"}, {No: 3, Source: "html"}, {No: 4, Source: "html", Current: true}},
		},
		{
			name: "same content from a lower source only touches",
			steps: []step{
				{"Frango", SourceAdmin, NewVersion},
				{"frango", SourceHTML, Unchanged},
			},
			want: []version{{No: 1, Source: "admin", Current: true}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, conn, _ := newStore(t)
			seedAdmin(t, conn)
			for i, st := range tt.steps {
				got, err := s.Save(context.Background(), lunch(st.dish), st.src, author(st.src))
				if err != nil {
					t.Fatal(err)
				}
				if got != st.want {
					t.Errorf("step %d (%s %s): Save = %d, want %d", i, st.src, st.dish, got, st.want)
				}
			}
			got := versions(t, conn)
			for i := range got {
				got[i].Seen = time.Time{}
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("versions (-want +got):\n%s", diff)
			}
		})
	}
}

func seedAdmin(t *testing.T, conn *sql.DB) {
	t.Helper()
	if _, err := conn.Exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (1, 'ana.l', 'x', 'admin', ?)`, t0); err != nil {
		t.Fatal(err)
	}
}

func TestSaveRecordsAuthor(t *testing.T) {
	s, conn, _ := newStore(t)
	seedAdmin(t, conn)
	mustSave(t, s, lunch("Peixe"), SourceHTML, NewVersion)
	mustSave(t, s, lunch("Frango"), SourceAdmin, NewVersion)
	rows, err := conn.Query(`SELECT source, created_by FROM menu_versions ORDER BY version_no`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var src string
		var by sql.NullInt64
		if err := rows.Scan(&src, &by); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s:%v", src, by))
	}
	if diff := cmp.Diff([]string{"html:{0 false}", "admin:{1 true}"}, got); diff != "" {
		t.Errorf("created_by (-want +got):\n%s", diff)
	}
}

func TestSaveUpdatesDishTags(t *testing.T) {
	s, conn, _ := newStore(t)
	mustSave(t, s, lunch("Rabanada"), SourceHTML, NewVersion)
	mustSave(t, s, lunch("Rabanada (contém glúten)"), SourceHTML, NewVersion)
	var tags string
	if err := conn.QueryRow(`SELECT tags FROM dishes WHERE norm_key = 'rabanada'`).Scan(&tags); err != nil {
		t.Fatal(err)
	}
	if tags != `["contém glúten"]` {
		t.Errorf("dishes.tags = %s, want the latest tags", tags)
	}
}

func TestSaveStoresUTC(t *testing.T) {
	s, conn, fc := newStore(t)
	sp, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	fc.Set(t0.In(sp))
	mustSave(t, s, lunch("Peixe"), SourceHTML, NewVersion)
	var created, seen string
	if err := conn.QueryRow(`SELECT CAST(created_at AS TEXT), CAST(last_seen_at AS TEXT) FROM menu_versions`).Scan(&created, &seen); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{created, seen} {
		if strings.Contains(v, "-03") || strings.Contains(v, "-0300") {
			t.Errorf("timestamp %q stored with the Brasília offset, want UTC", v)
		}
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
		{"bad component", scraper.Menu{Date: "2026-11-30", Kind: scraper.Almoco, Items: []scraper.Item{{Component: "lasanha", Dish: dish("Arroz")}}}},
		{"empty dish key", scraper.Menu{Date: "2026-11-30", Kind: scraper.Almoco, Items: []scraper.Item{{Component: "opcao", Dish: scraper.Dish{Name: "***"}}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := s.Save(context.Background(), tt.menu, SourceHTML, noAuthor); err == nil {
				t.Fatal("Save: expected an error")
			}
		})
	}
	for _, tt := range []struct {
		name string
		src  Source
		by   sql.NullInt64
	}{
		{"admin without author", SourceAdmin, noAuthor},
		{"report without author", SourceReport, noAuthor},
		{"scraper with author", SourceHTML, admin},
		{"unknown source", "email", noAuthor},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := s.Save(context.Background(), lunch("Arroz"), tt.src, tt.by); err == nil {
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

func cancelled(notice string) scraper.Menu {
	return scraper.Menu{Date: "2026-11-30", Kind: scraper.Almoco, Notice: notice}
}

// TestSaveNoticeFollowsItsSource: the notice has its own source (SPEC §3.4).
func TestSaveNoticeFollowsItsSource(t *testing.T) {
	type step struct {
		menu scraper.Menu
		src  Source
		want Result
	}
	tests := []struct {
		name       string
		steps      []step
		wantNotice string
	}{
		{
			name: "stale RSS with dishes does not clear a cancellation from the page",
			steps: []step{
				{lunch("Peixe"), SourceRSS, NewVersion},
				{cancelled("Não haverá almoço."), SourceHTML, NoticeOnly},
				{lunch("Peixe"), SourceRSS, Unchanged},
			},
			wantNotice: "Não haverá almoço.",
		},
		{
			name: "superseded page does not touch the admin notice",
			steps: []step{
				{scraper.Menu{Date: "2026-11-30", Kind: scraper.Almoco, Notice: "Almoço servido às 12h.", Items: lunch("Frango").Items}, SourceAdmin, NewVersion},
				{lunch("Peixe"), SourceHTML, Superseded},
				{cancelled("Outro aviso"), SourceHTML, Superseded},
			},
			wantNotice: "Almoço servido às 12h.",
		},
		{
			name: "the page replaces and clears its own notice",
			steps: []step{
				{cancelled("Não haverá almoço."), SourceHTML, NoticeOnly},
				{cancelled("Almoço servido normalmente."), SourceHTML, NoticeOnly},
				{lunch("Peixe"), SourceHTML, NewVersion},
			},
			wantNotice: "",
		},
		{
			// The day page is the authority on cancellations (#33).
			name: "RSS does not announce on a meal whose menu came from the page",
			steps: []step{
				{cancelled("Não haverá almoço."), SourceHTML, NoticeOnly},
				{lunch("Peixe"), SourceHTML, NewVersion},
				{cancelled("Aviso do feed"), SourceRSS, Superseded},
			},
			wantNotice: "",
		},
		{
			name: "RSS announces on a meal whose menu came from the RSS",
			steps: []step{
				{lunch("Peixe"), SourceRSS, NewVersion},
				{cancelled("Aviso do feed"), SourceRSS, NoticeOnly},
			},
			wantNotice: "Aviso do feed",
		},
		{
			name: "RSS announces on a meal without a menu",
			steps: []step{
				{cancelled("Aviso do feed"), SourceRSS, NoticeOnly},
			},
			wantNotice: "Aviso do feed",
		},
		{
			name: "page cancels a meal whose dishes the admin corrected",
			steps: []step{
				{lunch("Frango"), SourceAdmin, NewVersion},
				{cancelled("Não haverá almoço."), SourceHTML, NoticeOnly},
			},
			wantNotice: "Não haverá almoço.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, conn, _ := newStore(t)
			seedAdmin(t, conn)
			for i, st := range tt.steps {
				got, err := s.Save(context.Background(), st.menu, st.src, author(st.src))
				if err != nil {
					t.Fatal(err)
				}
				if got != st.want {
					t.Errorf("step %d (%s): Save = %d, want %d", i, st.src, got, st.want)
				}
			}
			if got := notice(t, dbq.New(conn)); got != tt.wantNotice {
				t.Errorf("notice = %q, want %q", got, tt.wantNotice)
			}
		})
	}
}

func dishRow(t *testing.T, conn *sql.DB, key string) (name, tags string) {
	t.Helper()
	if err := conn.QueryRow(`SELECT display_name, tags FROM dishes WHERE norm_key = ?`, key).Scan(&name, &tags); err != nil {
		t.Fatal(err)
	}
	return name, tags
}

func menuOn(date string, raw string) scraper.Menu {
	return scraper.Menu{Date: date, Kind: scraper.Almoco, Items: []scraper.Item{{Component: "sobremesa", Dish: dish(raw)}}}
}

func TestSaveDishFollowsLatestPublication(t *testing.T) {
	s, conn, _ := newStore(t)
	seedAdmin(t, conn)
	mustSave(t, s, menuOn("2026-12-01", "Rabanada (contém glúten)"), SourceHTML, NewVersion)
	// An admin fixes last week's menu, without tags: today's tags stay.
	mustSave(t, s, menuOn("2026-11-24", "rabanada"), SourceAdmin, NewVersion)
	if name, tags := dishRow(t, conn, "rabanada"); name != "Rabanada" || tags != `["contém glúten"]` {
		t.Errorf("dish = %q %s, want the newer publication kept", name, tags)
	}
	// A newer publication updates both.
	mustSave(t, s, menuOn("2026-12-08", "Rabanada Assada"), SourceHTML, NewVersion)
	mustSave(t, s, menuOn("2026-12-09", "RABANADA"), SourceHTML, NewVersion)
	if name, tags := dishRow(t, conn, "rabanada"); name != "RABANADA" || tags != "[]" {
		t.Errorf("dish = %q %s, want the newest publication", name, tags)
	}
}

func TestSaveAliasedDishUpdatesTagsOnly(t *testing.T) {
	s, conn, _ := newStore(t)
	mustSave(t, s, menuOn("2026-12-01", "Frango Grelhado"), SourceHTML, NewVersion)
	if _, err := conn.Exec(`INSERT INTO dish_aliases (norm_key, dish_id) VALUES ('file de frango grelhado', 1)`); err != nil {
		t.Fatal(err)
	}
	mustSave(t, s, menuOn("2026-12-02", "Filé de Frango Grelhado (não contém lactose)"), SourceHTML, NewVersion)
	if name, tags := dishRow(t, conn, "frango grelhado"); name != "Frango Grelhado" || tags != `["não contém lactose"]` {
		t.Errorf("dish = %q %s, want the name kept and the tags updated", name, tags)
	}
}

func TestSaveAliasesHashTheSame(t *testing.T) {
	s, conn, _ := newStore(t)
	mustSave(t, s, menuOn("2026-12-01", "Frango Grelhado"), SourceHTML, NewVersion)
	if _, err := conn.Exec(`INSERT INTO dish_aliases (norm_key, dish_id) VALUES ('file de frango grelhado', 1)`); err != nil {
		t.Fatal(err)
	}
	// The same dish under its alias is not a menu change.
	mustSave(t, s, menuOn("2026-12-01", "Filé de Frango Grelhado"), SourceHTML, Unchanged)
}

func TestSaveSpellingCorrections(t *testing.T) {
	s, conn, _ := newStore(t)
	seedAdmin(t, conn)
	mustSave(t, s, menuOn("2026-12-01", "GRAO DE BICO"), SourceRSS, NewVersion)
	// The page has the same dish, spelled better: the name is fixed, no new version.
	mustSave(t, s, menuOn("2026-12-01", "Grao de Bico"), SourceHTML, Unchanged)
	if name, _ := dishRow(t, conn, "grao de bico"); name != "Grao de Bico" {
		t.Errorf("name after the page = %q", name)
	}
	// RSS does not undo it.
	mustSave(t, s, menuOn("2026-12-01", "GRAO DE BICO"), SourceRSS, Unchanged)
	// An admin fixes the accents: Renamed.
	mustSave(t, s, menuOn("2026-12-01", "Grão de Bico"), SourceAdmin, Renamed)
	mustSave(t, s, menuOn("2026-12-01", "Grão de Bico"), SourceAdmin, Unchanged)
	if name, _ := dishRow(t, conn, "grao de bico"); name != "Grão de Bico" {
		t.Errorf("name after the admin = %q", name)
	}
	var n int
	if err := conn.QueryRow(`SELECT count(*) FROM menu_versions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("menu versions = %d, want only the first", n)
	}
}

func TestSaveDayPageRenameRespectsLatestPublication(t *testing.T) {
	// Issue #34: the RSS published the dish on an old meal, then a newer meal
	// spelled it better. Re-reading the old day page must not bring back the
	// old spelling, just as dishID does for new versions.
	s, conn, _ := newStore(t)
	seedAdmin(t, conn)
	mustSave(t, s, menuOn("2026-11-24", "PUDIM DE LEITE"), SourceRSS, NewVersion)
	mustSave(t, s, menuOn("2026-12-01", "Pudim de Leite"), SourceHTML, NewVersion)
	mustSave(t, s, menuOn("2026-11-24", "PUDIM de leite"), SourceHTML, Unchanged)
	if name, _ := dishRow(t, conn, "pudim de leite"); name != "Pudim de Leite" {
		t.Errorf("name = %q after re-reading an old day page, want the newer spelling kept", name)
	}

	// A human correction of the old meal still renames: it is deliberate.
	mustSave(t, s, menuOn("2026-11-24", "Pudim de leite"), SourceAdmin, Renamed)
	if name, _ := dishRow(t, conn, "pudim de leite"); name != "Pudim de leite" {
		t.Errorf("name = %q after the admin's correction, want it applied", name)
	}
}
