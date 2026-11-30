package scraper

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/shoui000/ruboxd/internal/clock"
)

const (
	// DefaultBaseURL is the RU site.
	DefaultBaseURL = "https://ru.ufes.br"
	// userAgent is deliberately generic (AGENTS.md: no identifying data).
	userAgent    = "Mozilla/5.0 (compatible; menu-reader/1.0)"
	maxBodyBytes = 4 << 20
)

// Client fetches menus from the RU site, at most one request per Interval.
type Client struct {
	BaseURL  string
	HTTP     *http.Client
	Interval time.Duration
	Clock    clock.Clock
	// Sleep waits for d or until ctx ends; replaced in tests.
	Sleep func(ctx context.Context, d time.Duration) error

	mu   sync.Mutex
	next time.Time // earliest instant for the next request
}

// NewClient returns a client with the production settings (SPEC §3.3).
func NewClient() *Client {
	return &Client{
		BaseURL:  DefaultBaseURL,
		HTTP:     &http.Client{Timeout: 20 * time.Second},
		Interval: time.Second,
		Clock:    clock.Real{},
		Sleep:    SleepContext,
	}
}

// RSS fetches and parses the weekly feed.
func (c *Client) RSS(ctx context.Context) ([]Menu, error) {
	body, err := c.get(ctx, "/rss.xml")
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return ParseRSS(body)
}

// Day fetches and parses every meal of date (YYYY-MM-DD).
func (c *Client) Day(ctx context.Context, date string) ([]Menu, error) {
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return nil, fmt.Errorf("fetch day: invalid date %q", date)
	}
	body, err := c.get(ctx, "/cardapio/"+date)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	doc, err := goquery.NewDocumentFromReader(body)
	if err != nil {
		return nil, fmt.Errorf("parse day %s: %w", date, err)
	}
	return ParseDayPage(doc)
}

func (c *Client) get(ctx context.Context, path string) (io.ReadCloser, error) {
	if err := c.wait(ctx); err != nil {
		return nil, err
	}
	url := strings.TrimRight(c.BaseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", url, err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("fetch %s: status %d", url, resp.StatusCode)
	}
	return &limitedBody{Reader: io.LimitReader(resp.Body, maxBodyBytes+1), closer: resp.Body, url: url}, nil
}

// wait blocks until the rate limit allows another request.
func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	now := c.Clock.Now()
	at := c.next
	if at.Before(now) {
		at = now
	}
	c.next = at.Add(c.Interval)
	c.mu.Unlock()
	if d := at.Sub(now); d > 0 {
		return c.Sleep(ctx, d)
	}
	return ctx.Err()
}

// SleepContext waits for d or until ctx ends.
func SleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// limitedBody fails instead of silently truncating an oversized page.
type limitedBody struct {
	io.Reader
	closer io.Closer
	url    string
	n      int64
}

func (b *limitedBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.n += int64(n)
	if b.n > maxBodyBytes {
		return n, fmt.Errorf("fetch %s: body larger than %d bytes", b.url, maxBodyBytes)
	}
	return n, err
}

func (b *limitedBody) Close() error { return b.closer.Close() }
