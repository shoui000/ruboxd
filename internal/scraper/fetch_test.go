package scraper

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"

	"github.com/shoui000/ruboxd/internal/clock"
)

// fakeSite serves the fixtures and records the requests it receives.
type fakeSite struct {
	mu       sync.Mutex
	paths    []string
	agents   []string
	handlers map[string]http.HandlerFunc
}

// handle sets the handler for path; safe while the server is running.
func (fs *fakeSite) handle(path string, h http.HandlerFunc) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.handlers[path] = h
}

func newFakeSite(t *testing.T) (*fakeSite, *httptest.Server) {
	t.Helper()
	fs := &fakeSite{handlers: map[string]http.HandlerFunc{}}
	serve := func(file, ctype string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			b, err := os.ReadFile("testdata/" + file)
			if err != nil {
				t.Error(err)
			}
			w.Header().Set("Content-Type", ctype)
			_, _ = w.Write(b)
		}
	}
	fs.handlers["/rss.xml"] = serve("rss-2026-11-30.xml", "application/rss+xml")
	fs.handlers["/cardapio/2026-11-30"] = serve("cardapio-2026-11-30.html", "text/html")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		fs.paths = append(fs.paths, r.URL.Path)
		fs.agents = append(fs.agents, r.UserAgent())
		h := fs.handlers[r.URL.Path]
		fs.mu.Unlock()
		if h == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return fs, srv
}

// testClient uses a fake clock; Sleep advances it and records each wait.
func testClient(baseURL string) (*Client, *[]time.Duration) {
	fc := clock.NewFake(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	var waits []time.Duration
	c := NewClient()
	c.BaseURL = baseURL
	c.Clock = fc
	c.Sleep = func(ctx context.Context, d time.Duration) error {
		waits = append(waits, d)
		fc.Advance(d)
		return ctx.Err()
	}
	return c, &waits
}

func TestClientDayAndRSS(t *testing.T) {
	site, srv := newFakeSite(t)
	c, _ := testClient(srv.URL)
	ctx := context.Background()

	day, skipped, err := c.Day(ctx, "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	if len(day) != 3 || day[1].Kind != Almoco || len(day[1].Items) != 8 {
		t.Errorf("unexpected day page result: %+v", day)
	}
	if len(skipped) != 0 {
		t.Errorf("day page skipped %q, want none", skipped)
	}
	feed, err := c.RSS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(feed.Menus) != 9 {
		t.Errorf("RSS returned %d menus, want 9 (the 10th item is a notice)", len(feed.Menus))
	}
	if skipped = feed.Skipped; len(skipped) != 1 || !strings.HasPrefix(skipped[0], "Funcionamento do desjejum") {
		t.Errorf("RSS skipped = %q, want the breakfast notice", skipped)
	}

	if diff := cmp.Diff([]string{"/cardapio/2026-11-30", "/rss.xml"}, site.paths); diff != "" {
		t.Errorf("requested paths (-want +got):\n%s", diff)
	}
	for _, ua := range site.agents {
		if ua != userAgent {
			t.Errorf("User-Agent = %q, want the generic %q", ua, userAgent)
		}
	}
}

func TestClientRateLimit(t *testing.T) {
	_, srv := newFakeSite(t)
	c, waits := testClient(srv.URL)
	for range 3 {
		if _, err := c.RSS(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	// First request goes out at once; the next two wait one interval each.
	if diff := cmp.Diff([]time.Duration{time.Second, time.Second}, *waits); diff != "" {
		t.Errorf("waits (-want +got):\n%s", diff)
	}
	// After a long pause there is nothing to wait for.
	c.Clock.(*clock.Fake).Advance(time.Minute)
	if _, err := c.RSS(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(*waits) != 2 {
		t.Errorf("waited after an idle minute: %v", *waits)
	}
}

func TestClientErrors(t *testing.T) {
	site, srv := newFakeSite(t)
	site.handle("/cardapio/2026-12-01", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	site.handle("/cardapio/2026-12-02", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", maxBodyBytes+10)))
	})
	site.handle("/cardapio/2026-12-05", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path, http.StatusFound) // loops forever
	})
	slow := make(chan struct{})
	t.Cleanup(func() { close(slow) })
	site.handle("/cardapio/2026-12-03", func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-slow:
		case <-r.Context().Done():
		}
	})

	tests := []struct {
		name    string
		date    string
		ctx     func() context.Context
		timeout time.Duration
		wantErr string
	}{
		{name: "invalid date", date: "30/11/2026", wantErr: "invalid date"},
		{name: "not found", date: "2026-11-29", wantErr: "status 404"},
		{name: "server error", date: "2026-12-01", wantErr: "status 500"},
		{name: "oversized page", date: "2026-12-02", wantErr: "larger than"},
		{name: "timeout", date: "2026-12-03", timeout: 50 * time.Millisecond, wantErr: "deadline exceeded"},
		{name: "too many redirects", date: "2026-12-05", wantErr: "redirects"},
		{name: "cancelled context", date: "2026-11-30", wantErr: "/cardapio/2026-11-30: wait: context canceled", ctx: func() context.Context {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := testClient(srv.URL)
			if tt.timeout > 0 {
				c.Timeout = tt.timeout
				c.Interval = 0 // the deadline adds maxRedirects × Interval
			}
			ctx := context.Background()
			if tt.ctx != nil {
				ctx = tt.ctx()
			}
			_, _, err := c.Day(ctx, tt.date)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want it to contain %q", err, tt.wantErr)
			}
			if got := errors.Is(err, ErrNotFound); got != (tt.name == "not found") {
				t.Errorf("errors.Is(err, ErrNotFound) = %v", got)
			}
		})
	}
}

func TestClientRedirectIsRateLimited(t *testing.T) {
	site, srv := newFakeSite(t)
	site.handle("/cardapio/2026-12-01", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/cardapio/2026-11-30", http.StatusMovedPermanently)
	})
	c, waits := testClient(srv.URL)
	if _, _, err := c.Day(context.Background(), "2026-12-01"); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"/cardapio/2026-12-01", "/cardapio/2026-11-30"}, site.paths); diff != "" {
		t.Errorf("requested paths (-want +got):\n%s", diff)
	}
	// The redirected request waits one interval like any other.
	if diff := cmp.Diff([]time.Duration{time.Second}, *waits); diff != "" {
		t.Errorf("waits (-want +got):\n%s", diff)
	}
	for _, ua := range site.agents {
		if ua != userAgent {
			t.Errorf("User-Agent = %q, want %q", ua, userAgent)
		}
	}
}

func TestClientRedirectLimit(t *testing.T) {
	site, srv := newFakeSite(t)
	// /chain/N redirects to /chain/N-1; /chain/0 redirects to the real page.
	for n := range 7 {
		path, next := fmt.Sprintf("/chain/%d", n), fmt.Sprintf("/chain/%d", n-1)
		if n == 0 {
			next = "/cardapio/2026-11-30"
		}
		site.handle(path, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, next, http.StatusFound)
		})
	}
	tests := []struct {
		redirects int
		wantErr   bool
	}{{5, false}, {6, true}}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%d redirects", tt.redirects), func(t *testing.T) {
			c, _ := testClient(srv.URL)
			body, _, err := c.get(context.Background(), fmt.Sprintf("/chain/%d", tt.redirects-1))
			if err == nil {
				body.Close()
			}
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestClientDayInLatin1(t *testing.T) {
	site, srv := newFakeSite(t)
	page, err := os.ReadFile("testdata/cardapio-2026-11-30.html")
	if err != nil {
		t.Fatal(err)
	}
	latin1, err := encoding.ReplaceUnsupported(charmap.ISO8859_1.NewEncoder()).Bytes(page)
	if err != nil {
		t.Fatal(err)
	}
	site.handle("/cardapio/2026-12-01", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=ISO-8859-1")
		_, _ = w.Write(latin1)
	})
	c, _ := testClient(srv.URL)
	day, _, err := c.Day(context.Background(), "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(day) != 3 || day[1].Kind != Almoco || day[1].Items[0].Component != "salada" {
		t.Fatalf("unexpected day page: %+v", day)
	}
	if got := day[2].Items[2].Dish.Name; got != "Almôndegas ao Sugo" {
		t.Errorf("dish name = %q, want the accents decoded", got)
	}
}

func TestClientCancelledWaitGivesSlotBack(t *testing.T) {
	_, srv := newFakeSite(t)
	c, waits := testClient(srv.URL)
	fc := c.Clock.(*clock.Fake)
	sleep := c.Sleep
	ctx := context.Background()
	if _, err := c.RSS(ctx); err != nil {
		t.Fatal(err)
	}
	// Ten requests cancelled while waiting must not push the next slot ahead.
	c.Sleep = func(context.Context, time.Duration) error { return context.Canceled }
	for range 10 {
		if _, err := c.RSS(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	}
	c.Sleep = sleep
	fc.Advance(time.Second)
	if _, err := c.RSS(ctx); err != nil {
		t.Fatal(err)
	}
	if len(*waits) != 0 {
		t.Errorf("waited %v after the slot was free", *waits)
	}
}

func TestSleepContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := SleepContext(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("SleepContext on cancelled ctx = %v", err)
	}
	if err := SleepContext(context.Background(), time.Millisecond); err != nil {
		t.Errorf("SleepContext = %v", err)
	}
}

// A Client built without NewClient has Timeout zero: like http.Client, zero
// means no deadline, not an immediate one.
func TestClientZeroTimeout(t *testing.T) {
	_, srv := newFakeSite(t)
	c, _ := testClient(srv.URL)
	c.Timeout, c.Interval = 0, 0 // a zero-value Client
	if _, _, err := c.Day(context.Background(), "2026-11-30"); err != nil {
		t.Fatalf("Day with Timeout 0 = %v, want no deadline", err)
	}
}
