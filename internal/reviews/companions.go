package reviews

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/shoui000/ruboxd/internal/auth"
	"github.com/shoui000/ruboxd/internal/db/dbq"
)

// Companion limits (SPEC §4).
const (
	MaxCompanions = 10 // tagged users per review
	MaxExtra      = 20 // people without an account (CHECK in the schema)
)

// Companion errors. The web layer maps them to messages in Portuguese.
var (
	ErrTooManyCompanions = errors.New("a review tags at most 10 people")
	ErrExtra             = errors.New("people without an account must be 0 to 20")
	ErrNotTagged         = errors.New("user is not tagged on this review")
)

// CompanionError lists the usernames a review cannot tag: Unknown ones do
// not exist or are banned; Declined ones said they were not there.
type CompanionError struct {
	Unknown, Declined []string
}

func (e *CompanionError) Error() string {
	return fmt.Sprintf("cannot tag: unknown %v, declined %v", e.Unknown, e.Declined)
}

// ParseCompanions splits what the user typed ("@ana.l, bia_m") into
// usernames, normalized and without repeats, in the order typed.
func ParseCompanions(fields ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range fields {
		for _, name := range strings.FieldsFunc(f, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' }) {
			name = auth.NormalizeUsername(strings.TrimPrefix(name, "@"))
			if name != "" && !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	return out
}

// saveCompanions replaces the companions of review id inside the Save
// transaction (Save already checked extra). The author is skipped: eating
// with yourself is a given.
func saveCompanions(ctx context.Context, q *dbq.Queries, authorID, id int64, names []string, extra int) error {
	declined := map[int64]bool{}
	ids, err := q.ListCompanionDeclines(ctx, id)
	if err != nil {
		return fmt.Errorf("companion declines: %w", err)
	}
	for _, d := range ids {
		declined[d] = true
	}
	var tagged []int64
	var bad CompanionError
	for _, name := range ParseCompanions(names...) {
		u, err := q.GetUserByUsername(ctx, name)
		switch {
		case errors.Is(err, sql.ErrNoRows) || err == nil && u.BannedAt.Valid:
			bad.Unknown = append(bad.Unknown, name)
		case err != nil:
			return fmt.Errorf("companion %q: %w", name, err)
		case u.ID == authorID:
		case declined[u.ID]:
			bad.Declined = append(bad.Declined, u.Username)
		default:
			tagged = append(tagged, u.ID)
		}
	}
	if len(bad.Unknown) > 0 || len(bad.Declined) > 0 {
		return &bad
	}
	if len(tagged) > MaxCompanions {
		return ErrTooManyCompanions
	}
	if err := q.DeleteReviewCompanions(ctx, id); err != nil {
		return fmt.Errorf("companions: %w", err)
	}
	for _, uid := range tagged {
		if err := q.InsertReviewCompanion(ctx, dbq.InsertReviewCompanionParams{ReviewID: id, UserID: uid}); err != nil {
			return fmt.Errorf("companion %d: %w", uid, err)
		}
	}
	if err := q.SetExtraCompanions(ctx, dbq.SetExtraCompanionsParams{ExtraCompanions: int64(extra), ID: id}); err != nil {
		return fmt.Errorf("extra companions: %w", err)
	}
	return nil
}

// Untag removes userID from the companions of reviewID ("Não estava") and
// remembers it, so the author cannot tag them there again.
func (s *Store) Untag(ctx context.Context, userID, reviewID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("untag %d from review %d: %w", userID, reviewID, err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)
	n, err := q.DeleteReviewCompanion(ctx, dbq.DeleteReviewCompanionParams{ReviewID: reviewID, UserID: userID})
	if err != nil {
		return fmt.Errorf("untag %d from review %d: %w", userID, reviewID, err)
	}
	if n == 0 {
		return ErrNotTagged
	}
	if err := q.InsertCompanionDecline(ctx, dbq.InsertCompanionDeclineParams{ReviewID: reviewID, UserID: userID}); err != nil {
		return fmt.Errorf("untag %d from review %d: %w", userID, reviewID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("untag %d from review %d: commit: %w", userID, reviewID, err)
	}
	return nil
}

// TaggableUsernames lists who can be tagged, for the form's suggestions.
func (s *Store) TaggableUsernames(ctx context.Context) ([]string, error) {
	names, err := dbq.New(s.db).ListTaggableUsernames(ctx)
	if err != nil {
		return nil, fmt.Errorf("taggable usernames: %w", err)
	}
	return names, nil
}
