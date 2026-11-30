package importer

import (
	"context"
	"database/sql"
	"errors"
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

// fakeFetcher records calls and returns one lunch per day page.
type fakeFetcher struct {
	calls []string
	fail  bool
}

func (f *fakeFetcher) RSS(context.Context) ([]scraper.Menu, error) {
	f.calls = append(f.calls, "rss")
	return nil, nil
}

func (f *fakeFetcher) Day(_ context.Context, date string) ([]scraper.Menu, error) {
	f.calls = append(f.calls, date)
	if f.fail {
		return nil, errors.New("ru.ufes.br is down")
	}
	return []scraper.Menu{{Date: date, Kind: scraper.Almoco, Items: []scraper.Item{
		{Component: "salada", Dish: scraper.ParseDish("Alface")},
	}}}, nil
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

	err := im.RunFull(context.Background())
	if err == nil || !strings.Contains(err.Error(), "status 404") {
		t.Errorf("RunFull = %v, want the 404s of the missing days", err)
	}

	var versions, cancelled int
	if err := conn.QueryRow(`SELECT count(*) FROM menu_versions`).Scan(&versions); err != nil {
		t.Fatal(err)
	}
	// RSS: 9 menus. Day page 30/11: lunch (new), dinner (same as RSS), breakfast cancelled.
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
	if ok != 2 || failed != 6 {
		t.Errorf("runs ok=%d error=%d, want 2 and 6", ok, failed)
	}
}

// cancelFetcher simulates shutdown arriving while a page is being fetched.
type cancelFetcher struct{ cancel context.CancelFunc }

func (f cancelFetcher) RSS(ctx context.Context) ([]scraper.Menu, error) { return nil, nil }

func (f cancelFetcher) Day(ctx context.Context, _ string) ([]scraper.Menu, error) {
	f.cancel()
	return nil, ctx.Err()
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
