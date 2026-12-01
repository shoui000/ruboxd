// Package auth holds the account rules: username and password validation,
// password hashing, sessions, CSRF and rate limiting (docs/SPEC.md §2, §7).
package auth

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

const (
	// DefaultCost is the bcrypt cost for new hashes (SPEC §1: bcrypt).
	DefaultCost = 12
	// MinPasswordLen is the minimum password length, in characters.
	MinPasswordLen = 10
	// MaxPasswordBytes is bcrypt's input limit; longer passwords would be
	// silently truncated, so they are rejected instead.
	MaxPasswordBytes = 72
)

// Validation errors. The web layer maps them to messages in Portuguese.
var (
	ErrUsernameLength  = errors.New("username must have 3 to 20 characters")
	ErrUsernameChars   = errors.New("username may only have lowercase letters, digits, '.' and '_'")
	ErrPasswordShort   = fmt.Errorf("password must have at least %d characters", MinPasswordLen)
	ErrPasswordLong    = fmt.Errorf("password must have at most %d bytes", MaxPasswordBytes)
	ErrPasswordInvalid = errors.New("password is not valid UTF-8")
)

var usernameRe = regexp.MustCompile(`^[a-z0-9._]+$`)

// NormalizeUsername trims spaces and lowercases s, so "Ana.L " and "ana.l"
// are the same account. Validate the result with ValidateUsername.
func NormalizeUsername(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// ValidateUsername checks a normalized username (SPEC §2): 3 to 20
// characters, only lowercase letters, digits, '.' and '_'.
func ValidateUsername(u string) error {
	if n := utf8.RuneCountInString(u); n < 3 || n > 20 {
		return ErrUsernameLength
	}
	if !usernameRe.MatchString(u) {
		return ErrUsernameChars
	}
	return nil
}

// ValidatePassword checks a new password: at least MinPasswordLen characters
// and at most MaxPasswordBytes bytes. Spaces count; nothing is trimmed.
func ValidatePassword(p string) error {
	if !utf8.ValidString(p) {
		return ErrPasswordInvalid
	}
	if utf8.RuneCountInString(p) < MinPasswordLen {
		return ErrPasswordShort
	}
	if len(p) > MaxPasswordBytes {
		return ErrPasswordLong
	}
	return nil
}

// Hasher hashes and checks passwords with bcrypt. The zero value uses
// DefaultCost; tests may set a lower Cost to run faster.
type Hasher struct {
	Cost int
}

func (h Hasher) cost() int {
	if h.Cost == 0 {
		return DefaultCost
	}
	return h.Cost
}

// Hash validates p and returns its bcrypt hash.
func (h Hasher) Hash(p string) (string, error) {
	if err := ValidatePassword(p); err != nil {
		return "", err
	}
	b, err := bcrypt.GenerateFromPassword([]byte(p), h.cost())
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(b), nil
}

// Check reports whether p matches hash. A malformed hash is an error, not a
// mismatch, so a corrupted row is noticed instead of locking the user out
// silently.
func (h Hasher) Check(hash, p string) (bool, error) {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(p))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, bcrypt.ErrMismatchedHashAndPassword):
		return false, nil
	default:
		return false, fmt.Errorf("check password: %w", err)
	}
}

// NeedsRehash reports whether hash was made with a cost other than the
// Hasher's, so it can be replaced after a successful login.
func (h Hasher) NeedsRehash(hash string) bool {
	c, err := bcrypt.Cost([]byte(hash))
	return err != nil || c != h.cost()
}

// CheckMissing spends the same time as Check against a real hash. Call it
// when the username does not exist, so the response time does not reveal
// which usernames are taken.
func (h Hasher) CheckMissing(p string) {
	_, _ = h.Check(h.dummy(), p)
}

// dummyHashes caches one hash per cost; computing it on every call would
// double the cost of a failed login.
var (
	dummyMu     sync.Mutex
	dummyHashes = map[int]string{}
)

func (h Hasher) dummy() string {
	dummyMu.Lock()
	defer dummyMu.Unlock()
	c := h.cost()
	if d, ok := dummyHashes[c]; ok {
		return d
	}
	b, err := bcrypt.GenerateFromPassword([]byte("ruboxd-dummy-password"), c)
	if err != nil {
		return "" // invalid cost: Check then fails fast, and Hash reports the error
	}
	dummyHashes[c] = string(b)
	return dummyHashes[c]
}
