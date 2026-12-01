package auth

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/clock"
)

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func TestLimiter(t *testing.T) {
	type step struct {
		at          time.Duration // since t0
		do          string        // "fail", "reset" or "check"
		wantBlocked bool
		wantWait    time.Duration
	}
	tests := []struct {
		name  string
		steps []step
	}{
		{
			name: "blocks at the Max-th failure",
			steps: []step{
				{0, "fail", false, 0},
				{time.Minute, "fail", false, 0},
				{2 * time.Minute, "check", false, 0},
				{2 * time.Minute, "fail", true, 13 * time.Minute}, // 3rd failure; the 1st expires at 15 min
			},
		},
		{
			name: "unblocks when the oldest failure leaves the window",
			steps: []step{
				{0, "fail", false, 0},
				{time.Minute, "fail", false, 0},
				{2 * time.Minute, "fail", true, 13 * time.Minute},
				{15*time.Minute - time.Second, "check", true, time.Second},
				{15 * time.Minute, "check", false, 0}, // the failure at 0 is exactly Window old
			},
		},
		{
			name: "failures spread over more than the window never block",
			steps: []step{
				{0, "fail", false, 0},
				{10 * time.Minute, "fail", false, 0},
				{20 * time.Minute, "fail", false, 0}, // the first one expired at 15 min
				{30 * time.Minute, "fail", false, 0},
			},
		},
		{
			name: "reset clears the key",
			steps: []step{
				{0, "fail", false, 0},
				{0, "fail", false, 0},
				{0, "fail", true, 15 * time.Minute},
				{time.Minute, "reset", false, 0},
				{time.Minute, "fail", false, 0},
			},
		},
		{
			name: "wait counts from the failure that keeps the key blocked",
			steps: []step{
				{0, "fail", false, 0},
				{5 * time.Minute, "fail", false, 0},
				{10 * time.Minute, "fail", true, 5 * time.Minute},
				{12 * time.Minute, "fail", true, 8 * time.Minute}, // 4 failures: fewer than 3 remain once the one at 5 min expires, at 20 min
				{20 * time.Minute, "check", false, 0},
			},
		},
		{
			name: "blocked key keeps counting failures",
			steps: []step{
				{0, "fail", false, 0},
				{0, "fail", false, 0},
				{0, "fail", true, 15 * time.Minute},
				{10 * time.Minute, "fail", true, 5 * time.Minute},
				{10 * time.Minute, "fail", true, 5 * time.Minute}, // 5 failures: unblocked when fewer than 3 remain, at 15 min
				{15 * time.Minute, "check", false, 0},             // only the two at 10 min are left
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fc := clock.NewFake(t0)
			l := NewLimiter(3, 15*time.Minute, fc)
			for i, st := range tt.steps {
				fc.Set(t0.Add(st.at))
				switch st.do {
				case "fail":
					l.Fail("10.0.0.1")
				case "reset":
					l.Reset("10.0.0.1")
				}
				blocked, wait := l.Blocked("10.0.0.1")
				if blocked != st.wantBlocked || wait != st.wantWait {
					t.Errorf("step %d (%s at %v): Blocked = %v, %v; want %v, %v", i, st.do, st.at, blocked, wait, st.wantBlocked, st.wantWait)
				}
			}
		})
	}
}

func TestDefaultLimits(t *testing.T) {
	// Many students share one IP (campus Wi-Fi, carrier NAT): the IP limit
	// must stay well above the per-username one.
	if LoginPerIP.Max < 5*LoginPerUsername.Max {
		t.Errorf("login per IP (%d) too close to per username (%d)", LoginPerIP.Max, LoginPerUsername.Max)
	}
	for _, l := range []Limit{LoginPerUsername, LoginPerIP, SignupPerIP} {
		if l.Max < 1 || l.Window <= 0 {
			t.Errorf("invalid limit %+v", l)
		}
	}
	lim := LoginPerUsername.New(clock.NewFake(t0))
	if lim.Max != LoginPerUsername.Max || lim.Window != LoginPerUsername.Window {
		t.Errorf("New = %d/%v, want %+v", lim.Max, lim.Window, LoginPerUsername)
	}
}

func TestLimiterKeysAreIndependent(t *testing.T) {
	l := NewLimiter(2, time.Hour, clock.NewFake(t0))
	l.Fail("ana.l")
	l.Fail("ana.l")
	if blocked, _ := l.Blocked("ana.l"); !blocked {
		t.Error("ana.l not blocked")
	}
	if blocked, _ := l.Blocked("leo_ec"); blocked {
		t.Error("leo_ec blocked by ana.l's failures")
	}
}

func TestLimiterForgetsOldKeys(t *testing.T) {
	fc := clock.NewFake(t0)
	l := NewLimiter(5, time.Minute, fc)
	for i := range pruneEvery - 1 {
		l.Fail(fmt.Sprintf("10.0.%d.%d", i/256, i%256))
	}
	fc.Advance(2 * time.Minute) // every failure so far expired
	l.Fail("10.9.9.9")          // reaching pruneEvery keys triggers the pruning
	if n := l.keys(); n != 1 {
		t.Errorf("tracked keys = %d, want 1 after pruning", n)
	}
}

func TestLimiterConcurrent(t *testing.T) {
	l := NewLimiter(1000, time.Hour, clock.NewFake(t0))
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				l.Fail("10.0.0.1")
				l.Blocked("10.0.0.1")
			}
		}()
	}
	wg.Wait()
	if blocked, _ := l.Blocked("10.0.0.1"); blocked {
		t.Error("500 failures blocked a limit of 1000")
	}
	l.Fail("10.0.0.1")
	if n := len(l.fails["10.0.0.1"]); n != 501 {
		t.Errorf("counted %d failures, want 501", n)
	}
}
