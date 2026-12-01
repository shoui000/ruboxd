package accounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/db/dbq"
)

// Invite rules (docs/SPEC.md §2).
const (
	// UserInviteQuota is how many invites a regular user may create, ever.
	// Revoked invites still count. Admins have no limit.
	UserInviteQuota = 2
	// DefaultInviteTTL is how long an invite link works (RUBOXD_INVITE_TTL).
	DefaultInviteTTL = 14 * 24 * time.Hour
)

// Invite errors. The web layer maps them to messages in Portuguese.
var (
	ErrQuotaExhausted = errors.New("invite quota exhausted")
	ErrBanned         = errors.New("user is banned")
	ErrInviteInvalid  = errors.New("invite does not exist")
	ErrInviteExpired  = errors.New("invite expired")
	ErrInviteRevoked  = errors.New("invite was revoked")
	ErrInviteUsed     = errors.New("invite was already used")
)

// InviteState is what the invites screen shows next to each invite.
type InviteState string

const (
	InvitePending InviteState = "pendente"
	InviteUsed    InviteState = "usado"
	InviteExpired InviteState = "expirado"
	InviteRevoked InviteState = "revogado"
)

// Invite is an invite as its creator sees it.
type Invite struct {
	ID        int64
	State     InviteState
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedBy    string // username, when used
	UsedAt    time.Time
	RevokedAt time.Time
}

// InviteCheck is what the sign-up page shows about a valid invite.
type InviteCheck struct {
	ID        int64
	InviterID int64
	Inviter   string
	ExpiresAt time.Time
}

// Quota is how many invites a user created and may still create.
type Quota struct {
	Used      int
	Limit     int // 0 with Unlimited
	Unlimited bool
}

// Left is how many invites the user may still create.
func (q Quota) Left() int {
	if q.Unlimited {
		return -1
	}
	return max(0, q.Limit-q.Used)
}

// InviteLifetime is how long new invites last.
func (s *Store) InviteLifetime() time.Duration { return s.inviteTTL() }

func (s *Store) inviteTTL() time.Duration {
	if s.InviteTTL > 0 {
		return s.InviteTTL
	}
	return DefaultInviteTTL
}

// InviteQuota returns the invite quota of creator.
func (s *Store) InviteQuota(ctx context.Context, creator dbq.User) (Quota, error) {
	n, err := dbq.New(s.db).CountInvitesCreatedBy(ctx, creator.ID)
	if err != nil {
		return Quota{}, fmt.Errorf("count invites of %d: %w", creator.ID, err)
	}
	if creator.Role == RoleAdmin {
		return Quota{Used: int(n), Unlimited: true}, nil
	}
	return Quota{Used: int(n), Limit: UserInviteQuota}, nil
}

// CreateInvite creates an invite by creator and returns the token for the
// link (/cadastro?convite=<token>). Only the token's SHA-256 is stored, so
// the link can never be shown again (ADR 0001). The quota is checked inside
// the write transaction, so two clicks at once cannot pass it.
func (s *Store) CreateInvite(ctx context.Context, creator dbq.User) (token string, inv Invite, err error) {
	return s.CreateInviteOnce(ctx, creator, "")
}

// ErrDuplicateRequest means an invite was already created by the same
// request key (the same form submitted twice).
var ErrDuplicateRequest = errors.New("invite already created by this request")

// CreateInviteOnce is CreateInvite with a request key (the id of the form):
// a second call with the same key creates nothing and returns
// ErrDuplicateRequest, even when both run at the same time. An empty key
// is not checked.
func (s *Store) CreateInviteOnce(ctx context.Context, creator dbq.User, requestKey string) (token string, inv Invite, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", Invite{}, fmt.Errorf("new invite token: %w", err)
	}
	hash := sha256.Sum256(raw)

	tx, err := s.db.BeginTx(ctx, nil) // IMMEDIATE (db.Open): writers wait in line
	if err != nil {
		return "", Invite{}, fmt.Errorf("create invite: %w", err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)
	// The caller's copy may be stale: a ban or role change that committed
	// before this transaction must count.
	creator, err = currentUser(ctx, q, creator.ID)
	if err != nil {
		return "", Invite{}, fmt.Errorf("create invite: %w", err)
	}
	if creator.BannedAt.Valid {
		return "", Invite{}, ErrBanned
	}
	if creator.Role != RoleAdmin {
		n, err := q.CountInvitesCreatedBy(ctx, creator.ID)
		if err != nil {
			return "", Invite{}, fmt.Errorf("create invite: %w", err)
		}
		if n >= UserInviteQuota {
			return "", Invite{}, ErrQuotaExhausted
		}
	}
	now := s.clock.Now().UTC()
	expires := now.Add(s.inviteTTL())
	id, err := q.CreateInvite(ctx, dbq.CreateInviteParams{
		TokenHash: hash[:], CreatedBy: creator.ID, CreatedAt: now, ExpiresAt: expires,
		RequestKey: sql.NullString{String: requestKey, Valid: requestKey != ""},
	})
	if db.IsUniqueViolation(err) && requestKey != "" {
		return "", Invite{}, ErrDuplicateRequest
	}
	if err != nil {
		return "", Invite{}, fmt.Errorf("create invite: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", Invite{}, fmt.Errorf("create invite: commit: %w", err)
	}
	inv = Invite{ID: id, State: InvitePending, CreatedAt: now, ExpiresAt: expires}
	return base64.RawURLEncoding.EncodeToString(raw), inv, nil
}

// tokenHash decodes a token from a link and hashes it. A token that is not
// 32 bytes of base64url cannot exist, so it is just ErrInviteInvalid.
func tokenHash(token string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return nil, ErrInviteInvalid
	}
	h := sha256.Sum256(raw)
	return h[:], nil
}

// CheckInvite says whether token can be used to sign up now. The sign-up
// page calls it before showing the form (SPEC §2).
func (s *Store) CheckInvite(ctx context.Context, token string) (InviteCheck, error) {
	return checkInvite(ctx, dbq.New(s.db), token, s.clock.Now())
}

func checkInvite(ctx context.Context, q *dbq.Queries, token string, now time.Time) (InviteCheck, error) {
	hash, err := tokenHash(token)
	if err != nil {
		return InviteCheck{}, err
	}
	row, err := q.GetInviteByHash(ctx, hash)
	if errors.Is(err, sql.ErrNoRows) {
		return InviteCheck{}, ErrInviteInvalid
	}
	if err != nil {
		return InviteCheck{}, fmt.Errorf("get invite: %w", err)
	}
	check := InviteCheck{ID: row.ID, InviterID: row.CreatedBy, Inviter: row.Inviter, ExpiresAt: row.ExpiresAt}
	switch state(row.UsedBy.Valid, row.RevokedAt.Valid, row.ExpiresAt, now) {
	case InviteUsed:
		return check, ErrInviteUsed
	case InviteRevoked:
		return check, ErrInviteRevoked
	case InviteExpired:
		return check, ErrInviteExpired
	}
	return check, nil
}

// state decides an invite's state. Used wins over revoked and expired (it
// happened first); revoked wins over expired (it was a decision). An invite
// expires at ExpiresAt exactly.
func state(used, revoked bool, expires, now time.Time) InviteState {
	switch {
	case used:
		return InviteUsed
	case revoked:
		return InviteRevoked
	case !now.Before(expires):
		return InviteExpired
	}
	return InvitePending
}

// ListInvites returns the invites creatorID made, newest first.
func (s *Store) ListInvites(ctx context.Context, creatorID int64) ([]Invite, error) {
	rows, err := dbq.New(s.db).ListInvitesCreatedBy(ctx, creatorID)
	if err != nil {
		return nil, fmt.Errorf("list invites of %d: %w", creatorID, err)
	}
	now := s.clock.Now()
	out := make([]Invite, len(rows))
	for i, r := range rows {
		out[i] = Invite{
			ID:        r.ID,
			State:     state(r.UsedBy.Valid, r.RevokedAt.Valid, r.ExpiresAt, now),
			CreatedAt: r.CreatedAt,
			ExpiresAt: r.ExpiresAt,
			UsedBy:    r.UsedByUsername.String,
			UsedAt:    r.UsedAt.Time,
			RevokedAt: r.RevokedAt.Time,
		}
	}
	return out, nil
}
