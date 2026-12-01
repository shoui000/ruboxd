package scraper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html/charset"

	"github.com/shoui000/ruboxd/internal/clock"
)

const (
	// DefaultBaseURL is the RU site.
	DefaultBaseURL = "https://ru.ufes.br"
	// userAgent is deliberately generic (AGENTS.md: no identifying data).
	userAgent    = "Mozilla/5.0 (compatible; menu-reader/1.0)"
	maxBodyBytes = 4 << 20
	maxRedirects = 5
)

// ErrNotFound is returned when the page does not exist, as happens with day
// pages the site has not published yet.
var ErrNotFound = errors.New("page not found")

// Client fetches menus from the RU site, at most one request per Interval.
type Client struct {
	BaseURL string
	HTTP    *http.Client
	// Timeout bounds each fetch, body included; zero means no deadline, as
	// in http.Client. The rate-limit waits of its redirects come on top of
	// it, so they never eat into the network time.
	Timeout  time.Duration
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
		HTTP:     &http.Client{},
		Timeout:  20 * time.Second,
		Interval: time.Second,
		Clock:    clock.Real{},
		Sleep:    SleepContext,
	}
}

// RSS fetches and parses the weekly feed. Titles of items that are not a
// meal menu come back in skipped, for the caller to log.
func (c *Client) RSS(ctx context.Context) (menus []Menu, skipped []string, err error) {
	body, _, err := c.get(ctx, "/rss.xml")
	if err != nil {
		return nil, nil, err
	}
	defer body.Close()
	return ParseRSS(body)
}

// Day fetches and parses every meal of date (YYYY-MM-DD). Titles of posts
// that are not a meal menu come back in skipped, for the caller to log.
func (c *Client) Day(ctx context.Context, date string) (menus []Menu, skipped []string, err error) {
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return nil, nil, fmt.Errorf("fetch day: invalid date %q", date)
	}
	body, contentType, err := c.get(ctx, "/cardapio/"+date)
	if err != nil {
		return nil, nil, err
	}
	defer body.Close()
	// The RSS declares its charset in the XML; the page does it in the header
	// or in a <meta> tag.
	utf8, err := charset.NewReader(body, contentType)
	if err != nil {
		return nil, nil, fmt.Errorf("parse day %s: charset: %w", date, err)
	}
	doc, err := goquery.NewDocumentFromReader(utf8)
	if err != nil {
		return nil, nil, fmt.Errorf("parse day %s: %w", date, err)
	}
	return ParseDayPage(doc)
}

// get fetches path and returns its body and Content-Type. The body must be
// closed; closing it also releases the fetch's timeout.
func (c *Client) get(ctx context.Context, path string) (io.ReadCloser, string, error) {
	url := strings.TrimRight(c.BaseURL, "/") + path
	if err := c.wait(ctx); err != nil {
		return nil, "", fmt.Errorf("fetch %s: wait: %w", url, err)
	}
	// Like http.Client, a zero Timeout means no deadline (only ctx's own).
	cancel := context.CancelFunc(func() {})
	if c.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, c.Timeout+maxRedirects*c.Interval)
	}
	ok := false
	defer func() {
		if !ok {
			cancel()
		}
	}()
	// Every redirect is another request to the RU site, so it goes through
	// the rate limit too (SPEC §3.3).
	hc := *c.HTTP
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects { // via holds the original request too
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		if err := c.wait(req.Context()); err != nil {
			return fmt.Errorf("wait: %w", err)
		}
		req.Header.Set("User-Agent", userAgent)
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", fmt.Errorf("fetch %s: %w", url, err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("fetch %s: %w", url, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, "", fmt.Errorf("fetch %s: status 404: %w", url, ErrNotFound)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, "", fmt.Errorf("fetch %s: status %d", url, resp.StatusCode)
	}
	ok = true
	body := &limitedBody{Reader: io.LimitReader(resp.Body, maxBodyBytes+1), closer: resp.Body, url: url, cancel: cancel}
	return body, resp.Header.Get("Content-Type"), nil
}

// wait blocks until the rate limit allows another request. A wait that is
// cancelled gives its slot back, unless a later request already took the
// following one.
func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	now := c.Clock.Now()
	at := c.next
	if at.Before(now) {
		at = now
	}
	booked := at.Add(c.Interval)
	c.next = booked
	c.mu.Unlock()

	err := ctx.Err()
	if d := at.Sub(now); d > 0 && err == nil {
		err = c.Sleep(ctx, d)
	}
	if err != nil {
		c.mu.Lock()
		if c.next.Equal(booked) {
			c.next = at
		}
		c.mu.Unlock()
	}
	return err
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
	cancel context.CancelFunc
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

func (b *limitedBody) Close() error {
	defer b.cancel()
	return b.closer.Close()
}
