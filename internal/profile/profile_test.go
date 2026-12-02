package profile

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/scraper"
)

var joined = time.Date(2026, 9, 3, 15, 0, 0, 0, time.UTC)

// seed creates ana.l (admin, nobody invited her), leo_ec (invited by ana.l)
// and bia_m (invited by leo_ec, no reviews).
func seed(t *testing.T) (*sql.DB, func(q string, args ...any)) {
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
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO users (id, username, password_hash, role, invited_by, created_at) VALUES
		(1, 'ana.l', 'x', 'admin', NULL, ?), (2, 'leo_ec', 'x', 'user', 1, ?), (3, 'bia_m', 'x', 'user', 2, ?)`,
		joined.AddDate(0, -1, 0), joined, joined)
	return conn, exec
}

// versions gives every meal a current menu version with the meal's id.
func versions(exec func(q string, args ...any)) {
	exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current)
		SELECT id, id, 1, randomblob(32), 'rss', ?1, ?1, 1 FROM meals`, joined)
}

func user(t *testing.T, conn *sql.DB, id int64) dbq.User {
	t.Helper()
	u, err := dbq.New(conn).GetUserByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestLoad(t *testing.T) {
	conn, exec := seed(t)
	exec(`INSERT INTO meals (id, date, kind) VALUES
		(1, '2026-11-26', 'desjejum'), (2, '2026-11-27', 'almoco'), (3, '2026-11-27', 'jantar'),
		(4, '2026-11-27', 'desjejum'), (5, '2026-11-30', 'almoco')`)
	versions(exec)
	exec(`INSERT INTO reviews (user_id, meal_id, menu_version_id, rating_x2, comment, status, created_at, updated_at) VALUES
		(2, 1, 1, 7, 'Pão quentinho hoje.', 'valid', ?1, ?1),
		(2, 2, 2, 2, '', 'invalid', ?1, ?1),
		(2, 3, 3, 5, '', 'pending', ?1, ?1),
		(2, 4, 4, 6, '', 'valid', ?1, ?1),
		(1, 5, 5, 10, 'Ótimo.', 'valid', ?1, ?1)`, joined)

	tests := []struct {
		name string
		id   int64
		want Profile
	}{
		{
			name: "invited user: invalid reviews listed but not counted",
			id:   2,
			want: Profile{
				Username: "leo_ec", Since: joined, InvitedBy: "ana.l",
				ReviewCount: 3, AvgX2: 6, // (7 + 5 + 6) / 3; the invalid 2 is left out
				Reviews: []Review{
					{MealID: 3, Date: "2026-11-27", Kind: scraper.Jantar, RatingX2: 5, Status: "pending"},
					{MealID: 2, Date: "2026-11-27", Kind: scraper.Almoco, RatingX2: 2, Status: "invalid"},
					{MealID: 4, Date: "2026-11-27", Kind: scraper.Desjejum, RatingX2: 6, Status: "valid"},
					{MealID: 1, Date: "2026-11-26", Kind: scraper.Desjejum, RatingX2: 7, Comment: "Pão quentinho hoje.", Status: "valid"},
				},
			},
		},
		{
			name: "first admin: nobody invited her",
			id:   1,
			want: Profile{
				Username: "ana.l", Since: joined.AddDate(0, -1, 0), ReviewCount: 1, AvgX2: 10,
				Reviews: []Review{{MealID: 5, Date: "2026-11-30", Kind: scraper.Almoco, RatingX2: 10, Comment: "Ótimo.", Status: "valid"}},
			},
		},
		{
			name: "no reviews",
			id:   3,
			want: Profile{Username: "bia_m", Since: joined, InvitedBy: "leo_ec"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewReader(conn).Load(context.Background(), user(t, conn, tt.id))
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Load (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLoadListsAtMostMaxReviews(t *testing.T) {
	conn, exec := seed(t)
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	for i := range MaxReviews + 1 {
		date := start.AddDate(0, 0, i).Format("2006-01-02")
		exec(`INSERT INTO meals (id, date, kind) VALUES (?, ?, 'almoco')`, i+1, date)
	}
	versions(exec)
	for i := range MaxReviews + 1 {
		exec(`INSERT INTO reviews (user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (2, ?1, ?1, 6, ?2, ?2)`, i+1, joined)
	}
	got, err := NewReader(conn).Load(context.Background(), user(t, conn, 2))
	if err != nil {
		t.Fatal(err)
	}
	if got.ReviewCount != MaxReviews+1 {
		t.Errorf("ReviewCount = %d, want %d: the count is not limited", got.ReviewCount, MaxReviews+1)
	}
	if len(got.Reviews) != MaxReviews {
		t.Fatalf("listed %d reviews, want %d", len(got.Reviews), MaxReviews)
	}
	newest := start.AddDate(0, 0, MaxReviews).Format("2006-01-02")
	if got.Reviews[0].Date != newest {
		t.Errorf("first review is of %s, want the newest meal %s", got.Reviews[0].Date, newest)
	}
	if last := got.Reviews[MaxReviews-1].Date; last == start.Format("2006-01-02") {
		t.Errorf("the oldest review (%s) is listed; the limit should drop it", last)
	}
}

func TestReviewsBeforeAcrossADay(t *testing.T) {
	// 49 lunches on 49 days, then the oldest day has all three meals: the
	// first page ends at that day's dinner, the next one has its lunch and
	// breakfast.
	conn, exec := seed(t)
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	id := 0
	add := func(date, kind string) {
		id++
		exec(`INSERT INTO meals (id, date, kind) VALUES (?, ?, ?)`, id, date, kind)
	}
	oldest := start.Format("2006-01-02")
	for _, k := range []string{"desjejum", "almoco", "jantar"} {
		add(oldest, k)
	}
	for i := 1; i < MaxReviews; i++ {
		add(start.AddDate(0, 0, i).Format("2006-01-02"), "almoco")
	}
	versions(exec)
	for m := 1; m <= id; m++ {
		exec(`INSERT INTO reviews (user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (2, ?1, ?1, 6, ?2, ?2)`, m, joined)
	}
	r := NewReader(conn)
	p, err := r.Load(context.Background(), user(t, conn, 2))
	if err != nil {
		t.Fatal(err)
	}
	last := p.Reviews[len(p.Reviews)-1]
	if !p.MoreReviews || last.Date != oldest || last.Kind != scraper.Jantar {
		t.Fatalf("first page ends at %s %s (more %v), want the oldest dinner", last.Date, last.Kind, p.MoreReviews)
	}
	c := CursorAfter(last)
	if c.String() != oldest+".1" {
		t.Errorf("cursor = %s", c)
	}
	next, more, err := r.ReviewsBefore(context.Background(), 2, c)
	if err != nil {
		t.Fatal(err)
	}
	if more || len(next) != 2 || next[0].Kind != scraper.Almoco || next[1].Kind != scraper.Desjejum {
		t.Errorf("next page = %+v (more %v), want that day's lunch and breakfast", next, more)
	}
}

func TestParseCursor(t *testing.T) {
	for in, ok := range map[string]bool{
		"2026-11-30.2": true, "2026-11-30.3": true, "2026-11-30.0": false, "2026-11-30.4": false,
		"2026-11-30": false, "ontem.1": false, "": false, "2026-11-30.x": false,
	} {
		c, got := ParseCursor(in)
		if got != ok || (ok && c.String() != in) {
			t.Errorf("ParseCursor(%q) = %v, %v", in, c, got)
		}
	}
}
