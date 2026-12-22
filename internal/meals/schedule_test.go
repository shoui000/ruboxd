package meals

import (
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/scraper"
)

// sp builds an instant in America/Sao_Paulo.
func sp(date string, hh, mm int) time.Time {
	d, err := time.ParseInLocation(DateLayout, date, Location)
	if err != nil {
		panic(err)
	}
	return time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, Location)
}

func TestParseSchedule(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "06:30,10:30,17:00", want: "06:30,10:30,17:00"},
		{in: " 07:00 , 11:00 , 17:30 ", want: "07:00,11:00,17:30"},
		{in: "00:00,12:00,23:59", want: "00:00,12:00,23:59"},
		{in: "06:30,10:30", wantErr: true},
		{in: "06:30,10:30,17:00,20:00", wantErr: true},
		{in: "6:30,10:30,17:00", wantErr: true},
		{in: "06:30,24:00,17:00", wantErr: true},
		{in: "06:30,10:60,17:00", wantErr: true},
		{in: "06h30,10:30,17:00", wantErr: true},
		{in: "10:30,06:30,17:00", wantErr: true}, // not increasing
		{in: "06:30,06:30,17:00", wantErr: true}, // equal
		{in: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			s, err := ParseSchedule(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseSchedule(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if err == nil && s.String() != tt.want {
				t.Errorf("ParseSchedule(%q) = %s, want %s", tt.in, s, tt.want)
			}
		})
	}
	if got := DefaultSchedule().String(); got != "06:45,11:00,17:15" {
		t.Errorf("DefaultSchedule = %s, want the SPEC §4 defaults", got)
	}
}

func TestOpens(t *testing.T) {
	s := DefaultSchedule()
	got, err := s.Opens("2026-12-01", scraper.Almoco)
	if err != nil {
		t.Fatal(err)
	}
	// 11:00 in Brasília is 14:00 UTC (no daylight saving since 2019).
	if want := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("Opens = %v, want %v", got, want)
	}
	if _, err := s.Opens("2026-12-01", "ceia"); err == nil {
		t.Error("Opens accepted an unknown meal")
	}
	if _, err := s.Opens("01/12/2026", scraper.Almoco); err == nil {
		t.Error("Opens accepted a date in the wrong format")
	}
}

func TestIsOpen(t *testing.T) {
	s := DefaultSchedule()
	tests := []struct {
		name string
		now  time.Time
		date string
		kind scraper.Kind
		want bool
	}{
		{"lunch a minute before it opens", sp("2026-12-01", 10, 59), "2026-12-01", scraper.Almoco, false},
		{"lunch exactly when it opens", sp("2026-12-01", 11, 0), "2026-12-01", scraper.Almoco, true},
		{"lunch one nanosecond early", sp("2026-12-01", 11, 0).Add(-time.Nanosecond), "2026-12-01", scraper.Almoco, false},
		{"dinner never closes", sp("2026-12-01", 23, 59), "2026-12-01", scraper.Jantar, true},
		{"yesterday's dinner stays open", sp("2026-12-02", 0, 0), "2026-12-01", scraper.Jantar, true},
		{"tomorrow's breakfast is closed", sp("2026-12-01", 23, 0), "2026-12-02", scraper.Desjejum, false},
		{"breakfast opens at 06:45", sp("2026-12-01", 6, 45), "2026-12-01", scraper.Desjejum, true},
		{"dinner closed in the afternoon", sp("2026-12-01", 17, 14), "2026-12-01", scraper.Jantar, false},
		{"Saturday lunch before 11:30", sp("2026-12-05", 11, 29), "2026-12-05", scraper.Almoco, false},
		{"Saturday lunch opens at 11:30", sp("2026-12-05", 11, 30), "2026-12-05", scraper.Almoco, true},
		{"Sunday follows the weekdays", sp("2026-12-06", 11, 0), "2026-12-06", scraper.Almoco, true},
		// 01:00 UTC on Dec 2 is still Dec 1, 22:00 in Brasília.
		{"time zone: UTC instant of the previous local day", time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC), "2026-12-02", scraper.Desjejum, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.IsOpen(tt.now, tt.date, tt.kind)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("IsOpen(%v, %s, %s) = %v, want %v", tt.now, tt.date, tt.kind, got, tt.want)
			}
		})
	}
}

func TestCurrent(t *testing.T) {
	s := DefaultSchedule()
	tests := []struct {
		now  time.Time
		want scraper.Kind
	}{
		{sp("2026-12-01", 0, 0), scraper.Desjejum}, // nothing opened yet
		{sp("2026-12-01", 6, 44), scraper.Desjejum},
		{sp("2026-12-01", 6, 45), scraper.Desjejum},
		{sp("2026-12-01", 10, 59), scraper.Desjejum},
		{sp("2026-12-01", 11, 0), scraper.Almoco},
		{sp("2026-12-01", 17, 14), scraper.Almoco},
		{sp("2026-12-01", 17, 15), scraper.Jantar},
		{sp("2026-12-01", 23, 59), scraper.Jantar},
		{sp("2026-12-05", 11, 15), scraper.Desjejum}, // Saturday: lunch opens at 11:30
		{sp("2026-12-05", 11, 30), scraper.Almoco},
		{time.Date(2026, 12, 1, 20, 15, 0, 0, time.UTC), scraper.Jantar},  // 17:15 in Brasília
		{time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC), scraper.Desjejum}, // 10:00 in Brasília, 13:00 in UTC
	}
	for _, tt := range tests {
		if got := s.Current(tt.now); got != tt.want {
			t.Errorf("Current(%v) = %s, want %s", tt.now, got, tt.want)
		}
	}
}

// A site that sets a later lunch keeps it on Saturdays too.
func TestSaturdayLunchOfCustomSchedule(t *testing.T) {
	for in, want := range map[string]time.Time{
		"06:45,12:00,17:15": sp("2026-12-05", 12, 0),
		"06:45,10:00,17:15": sp("2026-12-05", 11, 30),
	} {
		s, err := ParseSchedule(in)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := s.Opens("2026-12-05", scraper.Almoco); err != nil || !got.Equal(want) {
			t.Errorf("%s: Saturday lunch opens %v (%v), want %v", in, got, err, want)
		}
	}
}

func TestToday(t *testing.T) {
	tests := []struct {
		now  time.Time
		want string
	}{
		{time.Date(2026, 12, 2, 2, 59, 0, 0, time.UTC), "2026-12-01"}, // 23:59 in Brasília
		{time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC), "2026-12-02"},  // midnight in Brasília
		{sp("2026-12-31", 12, 0), "2026-12-31"},
	}
	for _, tt := range tests {
		if got := Today(tt.now); got != tt.want {
			t.Errorf("Today(%v) = %s, want %s", tt.now, got, tt.want)
		}
	}
}

func TestTimeOfDayString(t *testing.T) {
	for in, want := range map[TimeOfDay]string{0: "00:00", 6*60 + 30: "06:30", 23*60 + 59: "23:59"} {
		if got := in.String(); got != want {
			t.Errorf("TimeOfDay(%d) = %s, want %s", in, got, want)
		}
	}
}
