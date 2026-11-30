package clock

import (
	"testing"
	"time"
)

func TestFake(t *testing.T) {
	start := time.Date(2026, 11, 30, 10, 30, 0, 0, time.UTC)
	f := NewFake(start)

	if got := f.Now(); !got.Equal(start) {
		t.Fatalf("Now() = %v, want %v", got, start)
	}
	f.Advance(90 * time.Minute)
	if want := start.Add(90 * time.Minute); !f.Now().Equal(want) {
		t.Errorf("after Advance: Now() = %v, want %v", f.Now(), want)
	}
	later := start.AddDate(0, 0, 14)
	f.Set(later)
	if !f.Now().Equal(later) {
		t.Errorf("after Set: Now() = %v, want %v", f.Now(), later)
	}
}

func TestRealIsCurrent(t *testing.T) {
	before := time.Now()
	got := Real{}.Now()
	if got.Before(before) || got.Sub(before) > time.Second {
		t.Errorf("Real.Now() = %v, expected close to %v", got, before)
	}
}
