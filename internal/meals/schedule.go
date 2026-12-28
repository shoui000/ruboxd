// Package meals holds the meal schedule: when each meal of the day opens for
// reviews, in America/Sao_Paulo (docs/SPEC.md §4, §11.3).
package meals

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // meal times are in America/Sao_Paulo on any host

	"github.com/shoui000/ruboxd/internal/scraper"
)

// DateLayout is the format of meal dates (meals.date): a local date in
// America/Sao_Paulo.
const DateLayout = "2006-01-02"

// Kinds lists the meals of a day in the order they are served.
var Kinds = []scraper.Kind{scraper.Desjejum, scraper.Almoco, scraper.Jantar}

// Location is America/Sao_Paulo, the time zone of every meal date and time.
var Location = mustLoad("America/Sao_Paulo")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		// Unreachable: time/tzdata is embedded.
		panic(fmt.Sprintf("load time zone %s: %v", name, err))
	}
	return loc
}

// TimeOfDay is a wall-clock time in America/Sao_Paulo, in minutes after midnight.
type TimeOfDay int

// ParseTimeOfDay reads "HH:MM" (24 h).
func ParseTimeOfDay(s string) (TimeOfDay, error) {
	h, m, ok := strings.Cut(s, ":")
	if !ok || len(h) != 2 || len(m) != 2 {
		return 0, fmt.Errorf("invalid time %q, want HH:MM", s)
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, fmt.Errorf("invalid time %q, want HH:MM", s)
	}
	return TimeOfDay(hh*60 + mm), nil
}

// String formats t as "HH:MM", as the UI shows it ("abre às 11:00").
func (t TimeOfDay) String() string { return fmt.Sprintf("%02d:%02d", int(t)/60, int(t)%60) }

// saturdayLunch is when lunch opens on Saturdays, later than on weekdays
// (https://ru.ufes.br/horarios-de-funcionamento).
const saturdayLunch TimeOfDay = 11*60 + 30

// Schedule holds the opening time of each meal on weekdays, in Kinds order.
// On Saturdays lunch opens at saturdayLunch, or at its weekday time if that
// is later.
type Schedule struct {
	opens [3]TimeOfDay
}

// DefaultSchedule holds the regular hours of the RU of Goiabeiras: breakfast
// at 06:45, lunch at 11:00 and dinner at 17:15.
func DefaultSchedule() Schedule {
	return Schedule{opens: [3]TimeOfDay{6*60 + 45, 11 * 60, 17*60 + 15}}
}

// ParseSchedule reads "HH:MM,HH:MM,HH:MM" (breakfast, lunch, dinner), as in
// RUBOXD_MEAL_OPENS. The times must be strictly increasing.
func ParseSchedule(s string) (Schedule, error) {
	parts := strings.Split(s, ",")
	if len(parts) != len(Kinds) {
		return Schedule{}, fmt.Errorf("meal schedule %q: want 3 times (desjejum, almoço, jantar)", s)
	}
	var sc Schedule
	for i, p := range parts {
		t, err := ParseTimeOfDay(strings.TrimSpace(p))
		if err != nil {
			return Schedule{}, fmt.Errorf("meal schedule: %w", err)
		}
		if i > 0 && t <= sc.opens[i-1] {
			return Schedule{}, fmt.Errorf("meal schedule %q: times must be increasing", s)
		}
		sc.opens[i] = t
	}
	return sc, nil
}

// String formats s as ParseSchedule reads it.
func (s Schedule) String() string {
	return s.opens[0].String() + "," + s.opens[1].String() + "," + s.opens[2].String()
}

// opensOn returns the time of day kind opens on a day of the week.
func (s Schedule) opensOn(day time.Weekday, kind scraper.Kind) (TimeOfDay, error) {
	for i, k := range Kinds {
		if k == kind {
			if day == time.Saturday && kind == scraper.Almoco {
				return max(s.opens[i], saturdayLunch), nil
			}
			return s.opens[i], nil
		}
	}
	return 0, fmt.Errorf("unknown meal %q", kind)
}

// Opens returns the instant kind opens on date (YYYY-MM-DD, local).
func (s Schedule) Opens(date string, kind scraper.Kind) (time.Time, error) {
	d, err := time.ParseInLocation(DateLayout, date, Location)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid meal date %q: %w", date, err)
	}
	t, err := s.opensOn(d.Weekday(), kind)
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(d.Year(), d.Month(), d.Day(), int(t)/60, int(t)%60, 0, 0, Location), nil
}

// IsOpen reports whether the meal accepts reviews at now. A meal opens at its
// start time and never closes (SPEC §4): past meals stay open.
func (s Schedule) IsOpen(now time.Time, date string, kind scraper.Kind) (bool, error) {
	opens, err := s.Opens(date, kind)
	if err != nil {
		return false, err
	}
	return !now.Before(opens), nil
}

// Current returns the meal to show first on today's page at now: the last one
// that has opened, or breakfast before any opens.
func (s Schedule) Current(now time.Time) scraper.Kind {
	local := now.In(Location)
	minutes := TimeOfDay(local.Hour()*60 + local.Minute())
	cur := Kinds[0]
	for _, k := range Kinds {
		// Kinds are all known, so opensOn cannot fail.
		if t, err := s.opensOn(local.Weekday(), k); err == nil && minutes >= t {
			cur = k
		}
	}
	return cur
}

// Today returns now's date in America/Sao_Paulo (YYYY-MM-DD).
func Today(now time.Time) string { return now.In(Location).Format(DateLayout) }
