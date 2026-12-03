package backup

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db"
)

func openDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	return conn
}

func countUsers(t *testing.T, conn *sql.DB) int {
	t.Helper()
	var n int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSnapshotCopiesWhatIsStillInTheWAL(t *testing.T) {
	dir := t.TempDir()
	conn := openDB(t, filepath.Join(dir, "live.db"))
	// A small write stays in the -wal file (no checkpoint yet): a plain
	// copy of live.db would miss it.
	if _, err := conn.Exec(`INSERT INTO users (username, password_hash, created_at) VALUES ('ana.l', 'x', '2026-12-01')`); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, "live.db-wal")); err != nil || info.Size() == 0 {
		t.Fatalf("the write is not in the WAL (%v); the test would prove nothing", err)
	}
	out := filepath.Join(dir, "copy.db")
	if err := Snapshot(context.Background(), conn, out); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{out + "-wal", out + ".tmp"} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s exists; the copy must be one file", filepath.Base(f))
		}
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("copy mode = %o, want 600: it holds password hashes", perm)
	}
	if n := countUsers(t, openDB(t, out)); n != 1 {
		t.Errorf("copy has %d users, want 1", n)
	}
}

func TestSnapshotFailures(t *testing.T) {
	dir := t.TempDir()
	conn := openDB(t, filepath.Join(dir, "live.db"))
	tests := []struct {
		name string
		path string
		want error
	}{
		{"never overwrites a file", filepath.Join(dir, "live.db"), os.ErrExist},
		{"directory missing", filepath.Join(dir, "nope", "copy.db"), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Snapshot(context.Background(), conn, tt.path)
			if err == nil {
				t.Fatal("Snapshot succeeded")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if _, err := os.Stat(tt.path + ".tmp"); err == nil {
				t.Error("a .tmp file was left behind")
			}
		})
	}
	if n := countUsers(t, conn); n != 0 {
		t.Errorf("live database changed: %d users", n)
	}
}

func TestSnapshotReplacesAStaleTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	conn := openDB(t, filepath.Join(dir, "live.db"))
	out := filepath.Join(dir, "copy.db")
	if err := os.WriteFile(out+".tmp", []byte("half a copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Snapshot(context.Background(), conn, out); err != nil {
		t.Fatal(err)
	}
	countUsers(t, openDB(t, out))
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	slices.Sort(out)
	return out
}

func TestPrune(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{
		"ruboxd-20261128T030000Z.db", "ruboxd-20261129T030000Z.db", "ruboxd-20261130T030000Z.db",
		"ruboxd-20261201T030000Z.db", "ruboxd-manual.db", "notes.txt", "ruboxd-20261127T030000Z.db.tmp",
	} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "ruboxd-20261101T030000Z.db"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Prune(dir, 2); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"notes.txt", "ruboxd-20261101T030000Z.db", "ruboxd-20261127T030000Z.db.tmp",
		"ruboxd-20261130T030000Z.db", "ruboxd-20261201T030000Z.db", "ruboxd-manual.db",
	}
	if diff := cmp.Diff(want, names(t, dir)); diff != "" {
		t.Errorf("files (-want +got):\n%s", diff)
	}
	if err := Prune(dir, 0); err == nil {
		t.Error("Prune(keep 0) would delete every copy; want an error")
	}
	if err := Prune(dir, 10); err != nil {
		t.Errorf("Prune with fewer copies than keep: %v", err)
	}
}

// sleeper advances the fake clock instead of waiting, and stops after turns.
func sleeper(fc *clock.Fake, turns int, slept *[]time.Duration) func(context.Context, time.Duration) error {
	return func(ctx context.Context, d time.Duration) error {
		*slept = append(*slept, d)
		if len(*slept) == turns {
			return context.Canceled
		}
		fc.Advance(d)
		return nil
	}
}

func TestSchedulerRun(t *testing.T) {
	dir := t.TempDir()
	conn := openDB(t, filepath.Join(dir, "live.db"))
	// 03:00 in Brasília; the names are in UTC.
	fc := clock.NewFake(time.Date(2026, 12, 1, 3, 0, 0, 0, time.FixedZone("BRT", -3*60*60)))
	var slept []time.Duration
	logs := &bytes.Buffer{}
	s := Scheduler{
		DB: conn, Dir: filepath.Join(dir, "backups"), Every: 24 * time.Hour, Keep: 2,
		Clock: fc, Log: slog.New(slog.NewTextHandler(logs, nil)), Sleep: sleeper(fc, 3, &slept),
	}
	if err := s.Run(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want context.Canceled", err)
	}
	if diff := cmp.Diff([]time.Duration{24 * time.Hour, 24 * time.Hour, 24 * time.Hour}, slept); diff != "" {
		t.Errorf("sleeps (-want +got):\n%s", diff)
	}
	// Three copies (one per turn), the oldest pruned.
	want := []string{"ruboxd-20261202T060000Z.db", "ruboxd-20261203T060000Z.db"}
	if diff := cmp.Diff(want, names(t, s.Dir)); diff != "" {
		t.Errorf("backups (-want +got):\n%s", diff)
	}
	if got := strings.Count(logs.String(), "database backup written"); got != 3 {
		t.Errorf("logged %d backups, want 3:\n%s", got, logs)
	}
	info, err := os.Stat(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("backup dir mode = %o, want 700: copies hold password hashes", perm)
	}
}

func TestSchedulerKeepsGoingAfterAFailure(t *testing.T) {
	dir := t.TempDir()
	conn := openDB(t, filepath.Join(dir, "live.db"))
	conn.Close() // every copy fails
	fc := clock.NewFake(time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC))
	var slept []time.Duration
	logs := &bytes.Buffer{}
	s := Scheduler{
		DB: conn, Dir: filepath.Join(dir, "backups"), Every: time.Hour, Keep: 2,
		Clock: fc, Log: slog.New(slog.NewTextHandler(logs, nil)), Sleep: sleeper(fc, 2, &slept),
	}
	if err := s.Run(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want context.Canceled", err)
	}
	if got := strings.Count(logs.String(), "database backup failed"); got != 2 {
		t.Errorf("logged %d failures, want 2 (one per turn):\n%s", got, logs)
	}
}

// A crash loop must not replace the good copies with copies of a broken
// database: a restart only copies when the newest copy is old enough.
func TestSchedulerRestartWaitsForTheNewestCopy(t *testing.T) {
	dir := t.TempDir()
	conn := openDB(t, filepath.Join(dir, "live.db"))
	backups := filepath.Join(dir, "backups")
	if err := os.Mkdir(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"ruboxd-20261130T060000Z.db", "ruboxd-20261201T060000Z.db"} {
		if err := os.WriteFile(filepath.Join(backups, f), []byte("good"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name      string
		now       time.Time
		wantSleep []time.Duration
		wantFiles []string
	}{
		{
			name:      "newest copy is 1h old: wait 23h, then copy",
			now:       time.Date(2026, 12, 1, 7, 0, 0, 0, time.UTC),
			wantSleep: []time.Duration{23 * time.Hour, 24 * time.Hour},
			wantFiles: []string{"ruboxd-20261201T060000Z.db", "ruboxd-20261202T060000Z.db"},
		},
		{
			name:      "newest copy is older than a day: copy now",
			now:       time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC),
			wantSleep: []time.Duration{24 * time.Hour},
			wantFiles: []string{"ruboxd-20261202T060000Z.db", "ruboxd-20261203T090000Z.db"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fc := clock.NewFake(tt.now)
			var slept []time.Duration
			s := Scheduler{
				DB: conn, Dir: backups, Every: 24 * time.Hour, Keep: 2, Clock: fc,
				Log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), Sleep: sleeper(fc, len(tt.wantSleep), &slept),
			}
			if err := s.Run(context.Background()); !errors.Is(err, context.Canceled) {
				t.Fatalf("Run = %v", err)
			}
			if diff := cmp.Diff(tt.wantSleep, slept); diff != "" {
				t.Errorf("sleeps (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantFiles, names(t, backups)); diff != "" {
				t.Errorf("backups (-want +got):\n%s", diff)
			}
		})
	}
}
