package importer

import (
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
	fail    bool
	missing map[string]bool
	cancel  context.CancelFunc
}

func (f *fakeFetcher) RSS(context.Context) ([]scraper.Menu, []string, error) {
	f.calls = append(f.calls, "rss")
	return nil, nil, nil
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
	im, err := New(f, conn, fc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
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

func (f cancelFetcher) RSS(ctx context.Context) ([]scraper.Menu, []string, error) {
	return nil, nil, nil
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
	if status != "error" || !finished {
		t.Errorf("run left as status=%q finished=%v, want a finished error run", status, finished)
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
