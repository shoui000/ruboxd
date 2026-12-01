package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/alexedwards/scs/v2"

	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db/dbq"
)

// SessionLifetime is how long a sign-in lasts. Most people use the site on
// their phone in the RU line, so it is long; the token is renewed at sign-in.
const SessionLifetime = 30 * 24 * time.Hour

// SessionStore keeps scs sessions in the sessions table. Expiry is checked
// against the injected Clock, so tests can move time.
type SessionStore struct {
	q     *dbq.Queries
	clock clock.Clock
}

var (
	_ scs.CtxStore         = (*SessionStore)(nil)
	_ scs.IterableCtxStore = (*SessionStore)(nil)
)

// NewSessionStore returns a store on conn.
func NewSessionStore(conn *sql.DB, clk clock.Clock) *SessionStore {
	return &SessionStore{q: dbq.New(conn), clock: clk}
}

func unixSeconds(t time.Time) float64 { return float64(t.UnixNano()) / 1e9 }

// FindCtx returns the data of a session that has not expired.
func (s *SessionStore) FindCtx(ctx context.Context, token string) ([]byte, bool, error) {
	b, err := s.q.FindSession(ctx, dbq.FindSessionParams{Token: token, Now: unixSeconds(s.clock.Now())})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("find session: %w", err)
	}
	return b, true, nil
}

// CommitCtx creates or replaces a session.
func (s *SessionStore) CommitCtx(ctx context.Context, token string, b []byte, expiry time.Time) error {
	if err := s.q.CommitSession(ctx, dbq.CommitSessionParams{Token: token, Data: b, Expiry: unixSeconds(expiry)}); err != nil {
		return fmt.Errorf("commit session: %w", err)
	}
	return nil
}

// DeleteCtx removes a session.
func (s *SessionStore) DeleteCtx(ctx context.Context, token string) error {
	if err := s.q.DeleteSession(ctx, token); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// AllCtx returns every live session, so a ban can end all of a user's
// sessions (SPEC §2).
func (s *SessionStore) AllCtx(ctx context.Context) (map[string][]byte, error) {
	rows, err := s.q.ListSessions(ctx, unixSeconds(s.clock.Now()))
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	all := make(map[string][]byte, len(rows))
	for _, r := range rows {
		all[r.Token] = r.Data
	}
	return all, nil
}

// DeleteExpired removes expired sessions and returns how many it removed.
func (s *SessionStore) DeleteExpired(ctx context.Context) (int64, error) {
	n, err := s.q.DeleteExpiredSessions(ctx, unixSeconds(s.clock.Now()))
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return n, nil
}

// The context-free methods satisfy scs.Store; scs calls the Ctx ones.

func (s *SessionStore) Find(token string) ([]byte, bool, error) {
	return s.FindCtx(context.Background(), token)
}

func (s *SessionStore) Commit(token string, b []byte, expiry time.Time) error {
	return s.CommitCtx(context.Background(), token, b, expiry)
}

func (s *SessionStore) Delete(token string) error {
	return s.DeleteCtx(context.Background(), token)
}

// NewSessionManager returns the session manager of the site (SPEC §7):
// cookie "ruboxd_session", HttpOnly, SameSite=Lax and Secure unless secure
// is false (local development over plain HTTP).
func NewSessionManager(store *SessionStore, secure bool) *scs.SessionManager {
	sm := scs.New()
	sm.Store = store
	sm.Lifetime = SessionLifetime
	sm.Cookie.Name = "ruboxd_session"
	sm.Cookie.HttpOnly = true
	sm.Cookie.SameSite = http.SameSiteLaxMode
	sm.Cookie.Secure = secure
	sm.Cookie.Path = "/"
	sm.Cookie.Persist = true
	return sm
}

// csrfKey is where the session keeps its CSRF token.
const csrfKey = "csrf"

// CSRFToken returns the session's CSRF token, creating it on first use. The
// token is per session (SPEC §7) and goes in every form and HTMX request.
func CSRFToken(ctx context.Context, sm *scs.SessionManager) (string, error) {
	if t := sm.GetString(ctx, csrfKey); t != "" {
		return t, nil
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("new csrf token: %w", err)
	}
	t := base64.RawURLEncoding.EncodeToString(b[:])
	sm.Put(ctx, csrfKey, t)
	return t, nil
}

// ValidCSRF reports whether got matches the session's CSRF token, in
// constant time. A session without a token never validates.
func ValidCSRF(ctx context.Context, sm *scs.SessionManager, got string) bool {
	want := sm.GetString(ctx, csrfKey)
	return want != "" && subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

// SessionCleanupEvery is how often expired sessions are deleted.
const SessionCleanupEvery = time.Hour

// CleanExpired deletes expired sessions now and then every
// SessionCleanupEvery until ctx is cancelled, logging how many it removed.
// A failed pass is logged and retried on the next one. sleep waits between
// passes (scraper.SleepContext in production; tests pass a fake).
func (s *SessionStore) CleanExpired(ctx context.Context, sleep func(context.Context, time.Duration) error, log *slog.Logger) error {
	for {
		n, err := s.DeleteExpired(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			log.ErrorContext(ctx, "clean expired sessions", slog.Any("error", err))
		case n > 0:
			log.InfoContext(ctx, "expired sessions deleted", slog.Int64("sessions", n))
		}
		if err := sleep(ctx, SessionCleanupEvery); err != nil {
			return err
		}
	}
}
