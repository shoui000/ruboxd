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
	// OnFull, if set, is called (with the lock held, so it must not use the
	// Limiter) when the map is still full after a pruning: new keys count as
	// blocked until it has room again. It runs at most once every fullRetry.
	OnFull func()

	mu    sync.Mutex
	fails map[string][]time.Time // the last Max failure instants per key, oldest first

	maxKeys    int       // keys tracked at most; a new key beyond it counts as blocked
	nextPrune  int       // prune when the map reaches this many keys
	retryPrune time.Time // when full, earliest time to prune again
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

// Memory bounds. Keys with no recent failure are dropped when the map
// reaches pruneEvery keys, then twice the keys left after each pruning, so a
// failure costs amortized O(1). Beyond maxKeys a new key is not stored and
// counts as blocked; a full map is pruned again at most every fullRetry.
const (
	pruneEvery = 1024
	maxKeys    = 100_000
	fullRetry  = time.Minute
)

// NewLimiter returns a Limiter that blocks a key after max failures within window.
func NewLimiter(max int, window time.Duration, clk clock.Clock) *Limiter {
	return &Limiter{
		Max: max, Window: window, Clock: clk,
		fails:   map[string][]time.Time{},
		maxKeys: maxKeys, nextPrune: pruneEvery,
	}
}

// Blocked reports whether key is blocked now and, if so, how long until
// its oldest counted failure leaves the window.
func (l *Limiter) Blocked(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Clock.Now()
	f := l.recent(key, now)
	if len(f) == 0 && !l.room(now) {
		return true, l.retryPrune.Sub(now)
	}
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
	f := l.recent(key, now)
	if len(f) == 0 && !l.room(now) {
		return // counts as blocked already; storing it would grow the map
	}
	// Only the last Max failures decide Blocked: drop the oldest in place.
	if len(f) >= l.Max {
		n := copy(f, f[len(f)-l.Max+1:])
		f = f[:n]
	}
	l.fails[key] = append(f, now)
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

// room is called before adding a key: it prunes when the new key would
// reach nextPrune (or the map is full and fullRetry passed) and reports
// whether the key fits. l.mu must be held.
func (l *Limiter) room(now time.Time) bool {
	full := len(l.fails) >= l.maxKeys
	if len(l.fails)+1 >= l.nextPrune || (full && !now.Before(l.retryPrune)) {
		for key := range l.fails {
			l.recent(key, now)
		}
		l.nextPrune = max(2*len(l.fails), pruneEvery)
		if len(l.fails) >= l.maxKeys {
			l.retryPrune = now.Add(fullRetry)
			if l.OnFull != nil {
				l.OnFull()
			}
		}
	}
	return len(l.fails) < l.maxKeys
}

// keys reports how many keys are tracked (for tests).
func (l *Limiter) keys() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.fails)
}
