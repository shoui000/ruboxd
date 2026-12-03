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

func TestLimiterKeepsOnlyMaxFailuresPerKey(t *testing.T) {
	fc := clock.NewFake(t0)
	l := NewLimiter(3, 15*time.Minute, fc)
	for i := range 10_000 {
		fc.Set(t0.Add(time.Duration(i) * time.Millisecond))
		l.Fail("ana.l")
	}
	if n := len(l.fails["ana.l"]); n > l.Max {
		t.Errorf("kept %d failures for one key, want at most %d", n, l.Max)
	}
	// The kept ones are the newest: the key unblocks 15 min after the third to last.
	blocked, wait := l.Blocked("ana.l")
	if want := 15*time.Minute - 2*time.Millisecond; !blocked || wait != want {
		t.Errorf("Blocked = %v, %v; want true, %v", blocked, wait, want)
	}
}

func TestLimiterPruningIsAmortized(t *testing.T) {
	fc := clock.NewFake(t0)
	l := NewLimiter(5, time.Hour, fc)
	for i := range pruneEvery {
		l.Fail(fmt.Sprintf("10.0.%d.%d", i/256, i%256))
	}
	// Every key is recent, so the pruning kept them all and must not run
	// again on the next failure: it waits until the map doubles.
	if l.nextPrune != 2*(pruneEvery-1) {
		t.Errorf("nextPrune = %d, want %d", l.nextPrune, 2*(pruneEvery-1))
	}
	fc.Advance(2 * time.Hour)
	for i := range pruneEvery {
		l.Fail(fmt.Sprintf("10.1.%d.%d", i/256, i%256))
	}
	if n := l.keys(); n != pruneEvery {
		t.Errorf("tracked keys = %d, want %d (the old ones pruned)", n, pruneEvery)
	}
}

func TestLimiterCapsKeys(t *testing.T) {
	fc := clock.NewFake(t0)
	l := NewLimiter(5, 30*time.Second, fc) // a window shorter than fullRetry
	l.maxKeys = 3
	full := 0
	l.OnFull = func() { full++ }
	for _, k := range []string{"a", "b", "c"} {
		l.Fail(k)
	}
	if full != 0 {
		t.Errorf("OnFull called %d times before the map filled", full)
	}

	// Full: a new key counts as blocked and is not stored.
	if blocked, wait := l.Blocked("d"); !blocked || wait != fullRetry {
		t.Errorf("new key on a full map: Blocked = %v, %v; want true, %v", blocked, wait, fullRetry)
	}
	l.Fail("d")
	if n := l.keys(); n != 3 {
		t.Errorf("tracked keys = %d, want 3", n)
	}
	// Warned once, not on every request while full.
	if full != 1 {
		t.Errorf("OnFull called %d times, want 1", full)
	}
	// Known keys keep working.
	l.Fail("a")
	if got := len(l.fails["a"]); got != 2 {
		t.Errorf("a has %d failures, want 2", got)
	}

	// The keys expired, but a full map is scanned at most every fullRetry.
	fc.Advance(fullRetry - time.Second)
	if blocked, _ := l.Blocked("d"); !blocked {
		t.Error("d admitted before fullRetry")
	}

	fc.Advance(time.Second)
	if blocked, _ := l.Blocked("d"); blocked {
		t.Error("d still blocked after fullRetry with every old key expired")
	}
	l.Fail("d")
	if n := l.keys(); n != 1 {
		t.Errorf("tracked keys = %d, want 1", n)
	}
}
