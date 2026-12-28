package importer

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/notices"
	"github.com/shoui000/ruboxd/internal/scraper"
)

var sp = mustLoc("America/Sao_Paulo")

func mustLoc(name string) *time.Location {
	l, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return l
}

func at(hh, mm int) time.Time { return time.Date(2026, 11, 30, hh, mm, 0, 0, sp) }

func dish(raw string) scraper.Dish {
	d, ok := scraper.ParseDish(raw)
	if !ok {
		panic("test dish with empty name: " + raw)
	}
	return d
}

// fakeFetcher records calls and returns one lunch per day page. Days in
// missing answer 404; cancel, if set, is called on the first day page.
type fakeFetcher struct {
	calls   []string
	feed    scraper.Feed
	fail    bool
	missing map[string]bool
	cancel  context.CancelFunc
}

func (f *fakeFetcher) RSS(context.Context) (scraper.Feed, error) {
	f.calls = append(f.calls, "rss")
	return f.feed, nil
}

func (f *fakeFetcher) Day(_ context.Context, date string) ([]scraper.Menu, []string, error) {
	f.calls = append(f.calls, date)
	if f.cancel != nil {
		f.cancel()
	}
	if f.fail {
		return nil, nil, errors.New("ru.ufes.br is down")
	}
	if f.missing[date] {
		return nil, nil, fmt.Errorf("fetch /cardapio/%s: status 404: %w", date, scraper.ErrNotFound)
	}
	return []scraper.Menu{{Date: date, Kind: scraper.Almoco, Items: []scraper.Item{
		{Component: "salada", Dish: dish("Alface")},
	}}}, nil, nil
}

func newImporter(t *testing.T, f Fetcher, start time.Time) (*Importer, *clock.Fake, *sql.DB) {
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
	fc := clock.NewFake(start)
	im := New(f, conn, fc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return im, fc, conn
}

func TestRunRecordsFailuresAndKeepsGoing(t *testing.T) {
	f := &fakeFetcher{fail: true}
	im, _, conn := newImporter(t, f, at(12, 0))
	ctx := context.Background()

	if err := im.RunToday(ctx); err == nil || !strings.Contains(err.Error(), "down") {
		t.Fatalf("RunToday = %v, want the fetch error", err)
	}
	f.fail = false
	if err := im.RunToday(ctx); err != nil {
		t.Fatal(err)
	}

	runs, err := dbq.New(conn).ListScrapeRuns(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	type run struct {
		Status   string
		Error    string
		Versions int64
		Finished bool
	}
	var got []run
	for _, r := range runs {
		got = append(got, run{r.Status, r.Error.String, r.VersionsCreated, r.FinishedAt.Valid})
	}
	want := []run{
		{"ok", "", 1, true},
		{"error", "ru.ufes.br is down", 0, true},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("scrape_runs, newest first (-want +got):\n%s", diff)
	}
}

func TestRunFullWithFixtures(t *testing.T) {
	serve := func(file string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			b, err := os.ReadFile("../scraper/testdata/" + file)
			if err != nil {
				t.Error(err)
			}
			_, _ = w.Write(b)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/rss.xml", serve("rss-2026-11-30.xml"))
	mux.HandleFunc("/cardapio/2026-11-30", serve("cardapio-2026-11-30.html"))
	srv := httptest.NewServer(mux) // other days answer 404
	t.Cleanup(srv.Close)

	c := scraper.NewClient()
	c.BaseURL = srv.URL
	c.Sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	im, _, conn := newImporter(t, c, at(12, 0))

	// The other six days answer 404: not published yet, not an error.
	if err := im.RunFull(context.Background()); err != nil {
		t.Errorf("RunFull = %v, want nil", err)
	}

	var versions, cancelled int
	if err := conn.QueryRow(`SELECT count(*) FROM menu_versions`).Scan(&versions); err != nil {
		t.Fatal(err)
	}
	// Day page 30/11: lunch and dinner (new), breakfast cancelled.
	// RSS: 9 menus, and the dinner of 30/11 is the same as the page's.
	if versions != 10 {
		t.Errorf("menu versions = %d, want 10", versions)
	}
	if err := conn.QueryRow(`SELECT count(*) FROM meals WHERE notice <> ''`).Scan(&cancelled); err != nil {
		t.Fatal(err)
	}
	if cancelled != 1 {
		t.Errorf("meals with a notice = %d, want 1 (cancelled breakfast)", cancelled)
	}
	var ok, failed int
	if err := conn.QueryRow(`SELECT count(*) FILTER (WHERE status = 'ok'), count(*) FILTER (WHERE status = 'error') FROM scrape_runs`).Scan(&ok, &failed); err != nil {
		t.Fatal(err)
	}
	if ok != 8 || failed != 0 {
		t.Errorf("runs ok=%d error=%d, want 8 and 0", ok, failed)
	}
}

// cancelFetcher simulates shutdown arriving while a page is being fetched.
type cancelFetcher struct{ cancel context.CancelFunc }

func (f cancelFetcher) RSS(ctx context.Context) (scraper.Feed, error) {
	return scraper.Feed{}, nil
}

func (f cancelFetcher) Day(ctx context.Context, _ string) ([]scraper.Menu, []string, error) {
	f.cancel()
	return nil, nil, ctx.Err()
}

func TestRunIsRecordedWhenCancelledMidway(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	im, _, conn := newImporter(t, cancelFetcher{cancel}, at(12, 0))
	if err := im.RunToday(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("RunToday = %v, want context.Canceled", err)
	}
	var status string
	var finished bool
	if err := conn.QueryRow(`SELECT status, finished_at IS NOT NULL FROM scrape_runs`).Scan(&status, &finished); err != nil {
		t.Fatal(err)
	}
	if status != "cancelled" || !finished {
		t.Errorf("run left as status=%q finished=%v, want a finished cancelled run (not a failure)", status, finished)
	}
}

func TestRunFullOrderAndNotPublished(t *testing.T) {
	tests := []struct {
		name      string
		missing   []string
		wantErr   bool
		wantOK    int
		wantError int
	}{
		{name: "future days not published yet are ok", missing: []string{"2026-12-03", "2026-12-06"}, wantOK: 8},
		{name: "today missing is an error", missing: []string{"2026-11-30"}, wantErr: true, wantOK: 7, wantError: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFetcher{missing: map[string]bool{}}
			for _, d := range tt.missing {
				f.missing[d] = true
			}
			im, _, conn := newImporter(t, f, at(12, 0))
			err := im.RunFull(context.Background())
			if (err != nil) != tt.wantErr {
				t.Errorf("RunFull = %v, wantErr %v", err, tt.wantErr)
			}
			want := []string{"2026-11-30", "2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-05", "2026-12-06", "rss"}
			if diff := cmp.Diff(want, f.calls); diff != "" {
				t.Errorf("fetch order (-want +got):\n%s", diff)
			}
			var ok, failed int
			if err := conn.QueryRow(`SELECT count(*) FILTER (WHERE status = 'ok'), count(*) FILTER (WHERE status = 'error') FROM scrape_runs`).Scan(&ok, &failed); err != nil {
				t.Fatal(err)
			}
			if ok != tt.wantOK || failed != tt.wantError {
				t.Errorf("runs ok=%d error=%d, want %d and %d", ok, failed, tt.wantOK, tt.wantError)
			}
		})
	}
}

func TestRunFullStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &fakeFetcher{cancel: cancel}
	im, _, _ := newImporter(t, f, at(12, 0))
	err := im.RunFull(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("RunFull = %v, want context.Canceled", err)
	}
	// The remaining days are not attempted, so no "start scrape run" errors.
	if err != nil && strings.Contains(err.Error(), "start scrape run") {
		t.Errorf("RunFull kept going after cancel: %v", err)
	}
	if diff := cmp.Diff([]string{"2026-11-30"}, f.calls); diff != "" {
		t.Errorf("fetches after cancel (-want +got):\n%s", diff)
	}
}

func TestCloseInterrupted(t *testing.T) {
	im, _, conn := newImporter(t, &fakeFetcher{}, at(12, 0))
	ctx := context.Background()
	q := dbq.New(conn)
	// A process died mid-fetch and left this run open.
	if _, err := q.StartScrapeRun(ctx, dbq.StartScrapeRunParams{StartedAt: at(11, 0).UTC(), Source: "html", Url: "/cardapio/2026-11-30"}); err != nil {
		t.Fatal(err)
	}
	if err := im.RunToday(ctx); err != nil {
		t.Fatal(err)
	}
	if err := im.CloseInterrupted(ctx); err != nil {
		t.Fatal(err)
	}
	var status, msg string
	var finished bool
	if err := conn.QueryRow(`SELECT status, error, finished_at IS NOT NULL FROM scrape_runs WHERE id = 1`).Scan(&status, &msg, &finished); err != nil {
		t.Fatal(err)
	}
	if status != "error" || msg != "interrupted" || !finished {
		t.Errorf("left-over run = %s %q finished=%v, want a finished interrupted error", status, msg, finished)
	}
	var ok int
	if err := conn.QueryRow(`SELECT count(*) FROM scrape_runs WHERE status = 'ok'`).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	if ok != 1 {
		t.Errorf("finished runs touched: ok = %d, want 1", ok)
	}
}

func TestCloseInterruptedKeepsRecentRuns(t *testing.T) {
	// 12:00: serve started a fetch a minute ago and is still on it when
	// scrape-once starts on the same database (issue #35).
	im, _, conn := newImporter(t, &fakeFetcher{}, at(12, 0))
	ctx := context.Background()
	q := dbq.New(conn)
	for _, started := range []time.Time{at(11, 59), at(11, 50) /* exactly staleRunAfter */, at(11, 49)} {
		if _, err := q.StartScrapeRun(ctx, dbq.StartScrapeRunParams{StartedAt: started.UTC(), Source: "html", Url: "/cardapio/2026-11-30"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := im.CloseInterrupted(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := conn.Query(`SELECT status FROM scrape_runs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	want := []string{"running", "running", "error"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("statuses (-want +got):\n%s", diff)
	}
}

func TestRunFullClosesStaleRuns(t *testing.T) {
	// A run left open shortly before startup survives CloseInterrupted at
	// startup, so the next hourly pass must close it.
	im, _, conn := newImporter(t, &fakeFetcher{}, at(12, 0))
	ctx := context.Background()
	if _, err := dbq.New(conn).StartScrapeRun(ctx, dbq.StartScrapeRunParams{StartedAt: at(10, 30).UTC(), Source: "rss", Url: "/rss.xml"}); err != nil {
		t.Fatal(err)
	}
	_ = im.RunFull(ctx) // the fake fetcher's own results do not matter here
	var status string
	if err := conn.QueryRow(`SELECT status FROM scrape_runs WHERE id = 1`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "error" {
		t.Errorf("stale run status after RunFull = %q, want error", status)
	}
}

// weekFetcher returns many menus and cancels ctx while returning them.
type weekFetcher struct{ cancel context.CancelFunc }

func (f weekFetcher) RSS(context.Context) (scraper.Feed, error) {
	f.cancel()
	var out []scraper.Menu
	for d := 1; d <= 5; d++ {
		out = append(out, scraper.Menu{Date: fmt.Sprintf("2026-12-0%d", d), Kind: scraper.Almoco, Items: []scraper.Item{{Component: "salada", Dish: dish("Alface")}}})
	}
	return scraper.Feed{Menus: out}, nil
}

func (f weekFetcher) Day(context.Context, string) ([]scraper.Menu, []string, error) {
	return nil, nil, nil
}

func TestImportStopsSavingWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	im, _, conn := newImporter(t, weekFetcher{cancel}, at(12, 0))
	err := im.importOne(ctx, "rss", "/rss.xml", im.fetchRSS)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if n := strings.Count(err.Error(), "context canceled"); n != 1 {
		t.Errorf("error repeats the cancellation %d times: %v", n, err)
	}
	var meals int
	if err := conn.QueryRow(`SELECT count(*) FROM meals`).Scan(&meals); err != nil {
		t.Fatal(err)
	}
	if meals != 0 {
		t.Errorf("saved %d meals after cancel", meals)
	}
}

func TestNoticeIsLogged(t *testing.T) {
	f := &noticeFetcher{}
	var logs bytes.Buffer
	im, _, _ := newImporter(t, f, at(12, 0))
	im.log = slog.New(slog.NewTextHandler(&logs, nil))
	if err := im.RunToday(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "meal notice stored") || !strings.Contains(logs.String(), "greve") {
		t.Errorf("notice not logged:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "unknown dish marker") {
		t.Errorf("unknown marker not logged:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "tag dropped") || !strings.Contains(logs.String(), "Purê") {
		t.Errorf("dish that is not vegan after all not logged:\n%s", logs.String())
	}
}

type noticeFetcher struct{}

func (noticeFetcher) RSS(context.Context) (scraper.Feed, error) { return scraper.Feed{}, nil }

func (noticeFetcher) Day(_ context.Context, date string) ([]scraper.Menu, []string, error) {
	return []scraper.Menu{
		{Date: date, Kind: scraper.Jantar, Notice: "Não haverá jantar devido à greve."},
		{Date: date, Kind: scraper.Almoco, Items: []scraper.Item{
			{Component: "salada", Dish: dish("Farofa**")},
			{Component: "guarnicao", Dish: dish("Purê (contém lactose)***")},
		}},
	}, nil, nil
}

func TestRunFullStoresNotices(t *testing.T) {
	f := &fakeFetcher{feed: scraper.Feed{
		Menus:   []scraper.Menu{{Date: "2026-12-07", Kind: scraper.Jantar, Items: []scraper.Item{{Component: "salada", Dish: dish("Pepino")}}}},
		Notices: []scraper.Notice{{Title: "Recesso", URL: "https://ru.ufes.br/conteudo/recesso", Published: at(8, 0), LastDay: "2026-12-30"}},
	}}
	im, fc, conn := newImporter(t, f, at(12, 0))
	ctx := context.Background()
	if err := im.RunFull(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := notices.Active(ctx, conn, fc.Now())
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]notices.Notice{{Title: "Recesso", URL: "https://ru.ufes.br/conteudo/recesso"}}, got); diff != "" {
		t.Errorf("notices (-want +got):\n%s", diff)
	}

	// A failure to store the notices is recorded, but the menus still come in.
	if _, err := conn.Exec(`DROP TABLE ru_notices`); err != nil {
		t.Fatal(err)
	}
	f.feed.Menus[0].Date = "2026-12-08"
	if err := im.RunFull(ctx); err == nil {
		t.Error("RunFull hid the failure to store the notices")
	}
	var n int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM meals WHERE date = '2026-12-08' AND kind = 'jantar'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("the feed's dinner was not imported: %d, %v", n, err)
	}
}
