package notices

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/scraper"
)

func openDB(t *testing.T) *sql.DB {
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
	return conn
}

// day is noon UTC of a day of December 2026.
func day(d int) time.Time { return time.Date(2026, 12, d, 12, 0, 0, 0, time.UTC) }

func notice(name string, published int, lastDay string) scraper.Notice {
	return scraper.Notice{Title: name, URL: "https://ru.ufes.br/conteudo/" + name, Published: day(published), LastDay: lastDay}
}

func TestSync(t *testing.T) {
	recesso := notice("recesso", 21, "2027-01-20")
	greve := notice("greve", 20, "2026-12-23")
	renamed := recesso
	renamed.Title = "recesso-corrigido"

	tests := []struct {
		name string
		feed scraper.Feed // synced on Dec 22, after a feed with both notices
		now  time.Time
		want string
	}{
		{"same feed", scraper.Feed{Notices: []scraper.Notice{recesso, greve}, Oldest: day(16)}, day(22), "recesso greve"},
		{"pushed out by newer menus: kept", scraper.Feed{Oldest: day(22)}, day(22), "recesso greve"},
		{"taken down while older posts remain", scraper.Feed{Notices: []scraper.Notice{recesso}, Oldest: day(16)}, day(22), "recesso"},
		{"title changed", scraper.Feed{Notices: []scraper.Notice{renamed, greve}, Oldest: day(16)}, day(22), "recesso-corrigido greve"},
		{"empty feed: kept", scraper.Feed{}, day(22), "recesso greve"},
		{"on its last day", scraper.Feed{}, day(23), "recesso greve"},
		{"after its last day", scraper.Feed{}, day(24), "recesso"},
		// 01:00 UTC on Dec 24 is still Dec 23 in Brasília.
		{"last day counts in Brasília", scraper.Feed{}, time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC), "recesso greve"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, conn := context.Background(), openDB(t)
			if err := Sync(ctx, conn, scraper.Feed{Notices: []scraper.Notice{recesso, greve}, Oldest: day(16)}, day(21)); err != nil {
				t.Fatal(err)
			}
			if err := Sync(ctx, conn, tt.feed, tt.now); err != nil {
				t.Fatal(err)
			}
			got, err := Active(ctx, conn, tt.now)
			if err != nil {
				t.Fatal(err)
			}
			var titles []string
			for _, n := range got {
				titles = append(titles, n.Title)
			}
			if g := strings.Join(titles, " "); g != tt.want {
				t.Errorf("active = %q, want %q", g, tt.want)
			}
		})
	}
}

func TestActiveLimit(t *testing.T) {
	ctx, conn := context.Background(), openDB(t)
	var feed scraper.Feed
	for i, n := range []string{"a", "b", "c", "d"} {
		feed.Notices = append(feed.Notices, notice(n, 18+i, "2027-01-20"))
	}
	if err := Sync(ctx, conn, feed, day(22)); err != nil {
		t.Fatal(err)
	}
	got, err := Active(ctx, conn, day(22))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != Shown || got[0].Title != "d" {
		t.Errorf("active = %+v, want the %d newest", got, Shown)
	}
}
