// Package backup copies the SQLite database while the app runs and keeps
// the newest copies (docs/SPEC.md §10). A copy is made with VACUUM INTO,
// which reads one consistent snapshot even in WAL mode, so the app does
// not stop and the -wal file is not needed to restore it.
package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/shoui000/ruboxd/internal/clock"
)

const (
	prefix = "ruboxd-"
	suffix = ".db"
	// stamp names a copy after when it was made, in UTC. It sorts in time
	// order as text.
	stamp = "20060102T150405Z"
)

// Snapshot writes a consistent copy of conn's database to path. path must
// not exist. The copy goes to a temporary file first, so a crash never
// leaves a half-written file under the final name.
func Snapshot(ctx context.Context, conn *sql.DB, path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("backup to %s: %w", path, os.ErrExist)
	}
	tmp := path + ".tmp"
	_ = os.Remove(tmp) // left by a crash in the middle of a copy
	if _, err := conn.ExecContext(ctx, "VACUUM INTO ?", tmp); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("backup to %s: %w", path, err)
	}
	// SQLite creates the file with the umask's mode (often 644); the copy
	// holds password hashes, so only the owner reads it.
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("backup to %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("backup to %s: %w", path, err)
	}
	return nil
}

// Scheduler makes a copy in Dir every Every and keeps the Keep newest.
type Scheduler struct {
	DB    *sql.DB
	Dir   string
	Every time.Duration
	Keep  int
	Clock clock.Clock
	Log   *slog.Logger
	// Sleep waits d or until ctx ends (scraper.SleepContext in production).
	Sleep func(ctx context.Context, d time.Duration) error
}

// Run copies the database every s.Every until ctx ends. The first copy
// waits until the newest one in s.Dir is s.Every old, so restarts (even a
// crash loop over a broken database) do not push the good copies out. A
// failed copy is logged and retried at the next turn.
func (s Scheduler) Run(ctx context.Context) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return fmt.Errorf("backup dir: %w", err)
	}
	existing, err := copies(s.Dir)
	if err != nil {
		return err
	}
	if n := len(existing); n > 0 {
		last := copyTime(existing[n-1])
		if wait := s.Every - s.Clock.Now().Sub(last); wait > 0 {
			if err := s.Sleep(ctx, wait); err != nil {
				return err
			}
		}
	}
	for {
		if path, err := s.Once(ctx); err != nil {
			if ctx.Err() == nil {
				s.Log.ErrorContext(ctx, "database backup failed", slog.Any("error", err))
			}
		} else {
			s.Log.InfoContext(ctx, "database backup written", slog.String("file", filepath.Base(path)))
		}
		if err := s.Sleep(ctx, s.Every); err != nil {
			return err
		}
	}
}

// Once makes one copy now and removes the copies beyond s.Keep.
func (s Scheduler) Once(ctx context.Context) (string, error) {
	path := filepath.Join(s.Dir, prefix+s.Clock.Now().UTC().Format(stamp)+suffix)
	if err := Snapshot(ctx, s.DB, path); err != nil {
		return "", err
	}
	if err := Prune(s.Dir, s.Keep); err != nil {
		return path, err
	}
	return path, nil
}

// Prune removes the oldest copies in dir so that at most keep remain.
// Files that are not copies made by Scheduler are left alone.
func Prune(dir string, keep int) error {
	if keep < 1 {
		return fmt.Errorf("prune backups: keep must be at least 1, got %d", keep)
	}
	names, err := copies(dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range names[:max(0, len(names)-keep)] {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("prune backups: %w", err)
	}
	return nil
}

// copies lists the copies made by Scheduler in dir, oldest first.
func copies(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list backups: %w", err)
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && !copyTime(e.Name()).IsZero() {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

// copyTime is when the copy named "ruboxd-<stamp>.db" was made, or the zero
// time when name is not such a copy.
func copyTime(name string) time.Time {
	s, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return time.Time{}
	}
	s, ok = strings.CutSuffix(s, suffix)
	if !ok {
		return time.Time{}
	}
	t, err := time.Parse(stamp, s)
	if err != nil {
		return time.Time{}
	}
	return t
}
