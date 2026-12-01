package importer

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestInWindow(t *testing.T) {
	s := NewScheduler(mustImporter(t, &fakeFetcher{}, at(0, 0)))
	tests := []struct {
		t    time.Time
		want bool
	}{
		{at(6, 29), false},
		{at(6, 30), true},
		{at(8, 59), true},
		{at(9, 0), false},
		{at(12, 0), true},
		{at(13, 30), false},
		{at(16, 0), true},
		{at(19, 29), true},
		{at(19, 30), false},
		{at(3, 0), false},
		// 12:00 in São Paulo is 15:00 UTC: windows follow local time, not UTC.
		{time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC), true},
		{time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), false},
	}
	for _, tt := range tests {
		t.Run(tt.t.String(), func(t *testing.T) {
			if got := s.inWindow(tt.t); got != tt.want {
				t.Errorf("inWindow = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTickSchedule(t *testing.T) {
	f := &fakeFetcher{}
	im, fc, _ := newImporter(t, f, at(3, 0))
	sch := NewScheduler(im)
	ctx := context.Background()
	week := []string{"2026-11-30", "2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-05", "2026-12-06", "rss"}

	steps := []struct {
		name      string
		now       time.Time
		wantCalls []string
		wantWait  time.Duration
	}{
		{"first tick runs the full import", at(3, 0), week, time.Hour},
		{"nothing due yet", at(3, 30), nil, 30 * time.Minute},
		{"hourly full import", at(4, 0), week, time.Hour},
		{"full import right before breakfast", at(6, 0), week, 30 * time.Minute},
		{"window opens: only today", at(6, 30), []string{"2026-11-30"}, 15 * time.Minute},
		{"every 15 minutes inside the window", at(6, 45), []string{"2026-11-30"}, 15 * time.Minute},
		{"hour after the last full run", at(7, 0), week, 15 * time.Minute},
		{"window closed: wait for the next full run", at(9, 0), week, time.Hour},
		{"after dinner the next check is the hourly run", at(20, 0), week, time.Hour},
	}
	for _, s := range steps {
		t.Run(s.name, func(t *testing.T) {
			fc.Set(s.now)
			f.calls = nil
			wait := sch.Tick(ctx)
			if diff := cmp.Diff(s.wantCalls, f.calls); diff != "" {
				t.Errorf("calls (-want +got):\n%s", diff)
			}
			if wait != s.wantWait {
				t.Errorf("wait = %v, want %v", wait, s.wantWait)
			}
		})
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	s := NewScheduler(mustImporter(t, &fakeFetcher{}, at(3, 0)))
	ctx, cancel := context.WithCancel(context.Background())
	ticks := 0
	sleep := func(ctx context.Context, _ time.Duration) error {
		ticks++
		if ticks == 2 {
			cancel()
		}
		return ctx.Err()
	}
	if err := s.Run(ctx, sleep); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if ticks != 2 {
		t.Errorf("ticks = %d, want 2", ticks)
	}
}

// End to end: the real client against the saved RU pages.

func mustImporter(t *testing.T, f Fetcher, start time.Time) *Importer {
	t.Helper()
	im, _, _ := newImporter(t, f, start)
	return im
}
