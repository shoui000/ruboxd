package accounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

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
// the link can never be shown again (ADR 0001). The ban, the role and the
// quota are checked inside the write transaction, so neither two clicks at
// once nor a ban at the same moment can get past them.
func (s *Store) CreateInvite(ctx context.Context, creator dbq.User) (token string, inv Invite, err error) {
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
	// Role and ban come from the database, inside the transaction: creator
	// may have been loaded before a ban, which revokes unused invites
	// (SPEC §2), and an invite created after it would survive the ban.
	access, err := q.GetUserAccess(ctx, creator.ID)
	if err != nil {
		return "", Invite{}, fmt.Errorf("create invite: user %d: %w", creator.ID, err)
	}
	if access.BannedAt.Valid {
		return "", Invite{}, ErrBanned
	}
	if access.Role != RoleAdmin {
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
	})
	if err != nil {
		return "", Invite{}, fmt.Errorf("create invite: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", Invite{}, fmt.Errorf("create invite: commit: %w", err)
	}
	inv = Invite{ID: id, State: InvitePending, CreatedAt: now, ExpiresAt: expires}
	return base64.RawURLEncoding.EncodeToString(raw), inv, nil
}
