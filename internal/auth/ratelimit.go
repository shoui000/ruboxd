package auth

import (
	"sync"
	"time"

	"github.com/shoui000/ruboxd/internal/clock"
)

// Limiter counts failures per key (an IP or a username) in a sliding window
// and blocks a key that reaches Max failures (SPEC §7). It lives in memory:
// a restart clears it, which is acceptable for a small closed site.
// It is safe for concurrent use.
type Limiter struct {
	Max    int           // failures allowed in Window; the Max-th one blocks
	Window time.Duration // how long a failure counts
	Clock  clock.Clock

	mu    sync.Mutex
	fails map[string][]time.Time // failure instants per key, oldest first
}

// Limit is a number of failures allowed in a window.
type Limit struct {
	Max    int
	Window time.Duration
}

// New returns a Limiter enforcing l.
func (l Limit) New(clk clock.Clock) *Limiter { return NewLimiter(l.Max, l.Window, clk) }

// Default limits (SPEC §7). Many students share one IP (campus Wi-Fi,
// carrier NAT), so the per-IP limits are loose and the per-username one
// does the real work against password guessing.
var (
	LoginPerUsername = Limit{Max: 5, Window: 15 * time.Minute}
	LoginPerIP       = Limit{Max: 50, Window: 15 * time.Minute}
	SignupPerIP      = Limit{Max: 10, Window: time.Hour}
)

// pruneEvery bounds memory: once the map has this many keys, keys with no
// recent failure are dropped.
const pruneEvery = 1024

// NewLimiter returns a Limiter that blocks a key after max failures within window.
func NewLimiter(max int, window time.Duration, clk clock.Clock) *Limiter {
	return &Limiter{Max: max, Window: window, Clock: clk, fails: map[string][]time.Time{}}
}

// Blocked reports whether key is blocked now and, if so, how long until
// its oldest counted failure leaves the window.
func (l *Limiter) Blocked(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Clock.Now()
	f := l.recent(key, now)
	if len(f) < l.Max {
		return false, 0
	}
	// Unblocked when enough failures expire to drop below Max.
	return true, f[len(f)-l.Max].Add(l.Window).Sub(now)
}

// Fail records a failure for key.
func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Clock.Now()
	l.fails[key] = append(l.recent(key, now), now)
	if len(l.fails) >= pruneEvery {
		l.prune(now)
	}
}

// Reset forgets key's failures, e.g. after a successful login.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}

// recent drops the failures of key that left the window and returns the rest.
// l.mu must be held.
func (l *Limiter) recent(key string, now time.Time) []time.Time {
	f := l.fails[key]
	i := 0
	for i < len(f) && !f[i].After(now.Add(-l.Window)) {
		i++
	}
	if i == len(f) {
		delete(l.fails, key)
		return nil
	}
	f = f[i:]
	l.fails[key] = f
	return f
}

// prune drops every key with no failure in the window. l.mu must be held.
func (l *Limiter) prune(now time.Time) {
	for key := range l.fails {
		l.recent(key, now)
	}
}

// keys reports how many keys are tracked (for tests).
func (l *Limiter) keys() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.fails)
}
