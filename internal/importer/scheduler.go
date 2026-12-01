package importer

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/shoui000/ruboxd/internal/meals"
)

const (
	fullEvery  = 60 * time.Minute // RSS + HTML of today and the next 6 days
	quickEvery = 15 * time.Minute // HTML of today, inside meal windows
)

// window is a local-time interval [start, end) in minutes since midnight.
type window struct{ start, end int }

// Busy periods when the menu is most likely to change (SPEC §3.3).
var windows = []window{{6*60 + 30, 9 * 60}, {10 * 60, 13*60 + 30}, {16 * 60, 19*60 + 30}}

// Scheduler decides when the Importer runs (SPEC §3.3): a full import every
// hour and today's page every 15 minutes inside meal windows.
type Scheduler struct {
	im                  *Importer
	nextFull, nextQuick time.Time
}

// NewScheduler returns a Scheduler whose first Tick runs a full import.
func NewScheduler(im *Importer) *Scheduler { return &Scheduler{im: im} }

// Tick does whatever is due now and returns how long to wait before the
// next call. Failures are logged (and recorded in scrape_runs when the run
// got that far); they never stop the schedule. Runs are scheduled from the
// time they started, so a slow run does not push the following ones back.
func (s *Scheduler) Tick(ctx context.Context) time.Duration {
	start := s.im.clock.Now()
	switch {
	case !start.Before(s.nextFull):
		s.logFailure(ctx, "full", s.im.RunFull(ctx))
		s.nextFull = start.Add(fullEvery)
		s.nextQuick = start.Add(quickEvery) // the full run already read today
	case s.inWindow(start) && !start.Before(s.nextQuick):
		s.logFailure(ctx, "today", s.im.RunToday(ctx))
		s.nextQuick = start.Add(quickEvery)
	}

	now := s.im.clock.Now() // the run itself took time
	next := s.nextFull
	if q := s.nextQuickCheck(now); q.Before(next) {
		next = q
	}
	return max(next.Sub(now), time.Second)
}

func (s *Scheduler) logFailure(ctx context.Context, run string, err error) {
	if err != nil && ctx.Err() == nil {
		s.im.log.ErrorContext(ctx, "scheduled import failed", slog.String("run", run), slog.Any("error", err))
	}
}

// nextQuickCheck is when the next quick run could happen: the scheduled
// time if it falls inside a window, otherwise the start of the next window.
func (s *Scheduler) nextQuickCheck(now time.Time) time.Time {
	at := s.nextQuick
	if at.Before(now) {
		at = now
	}
	if s.inWindow(at) {
		return at
	}
	return s.nextWindowStart(at)
}

// Run calls Tick until ctx is cancelled, sleeping with sleep between calls.
// It returns the error that stopped the sleep, usually ctx.Err().
func (s *Scheduler) Run(ctx context.Context, sleep func(context.Context, time.Duration) error) error {
	for {
		if err := sleep(ctx, s.Tick(ctx)); err != nil {
			return fmt.Errorf("scheduler: %w", err)
		}
	}
}

func (s *Scheduler) inWindow(t time.Time) bool {
	l := t.In(meals.Location)
	m := l.Hour()*60 + l.Minute()
	for _, w := range windows {
		if m >= w.start && m < w.end {
			return true
		}
	}
	return false
}

func (s *Scheduler) nextWindowStart(t time.Time) time.Time {
	l := t.In(meals.Location)
	midnight := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, meals.Location)
	for day := range 2 {
		base := midnight.AddDate(0, 0, day)
		for _, w := range windows {
			if start := base.Add(time.Duration(w.start) * time.Minute); start.After(t) {
				return start
			}
		}
	}
	return t.Add(24 * time.Hour) // unreachable: windows exist every day
}
