package auth

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// fast keeps the tests quick; one test checks DefaultCost on its own.
var fast = Hasher{Cost: bcrypt.MinCost}

func TestValidateUsername(t *testing.T) {
	tests := []struct {
		in   string
		want error
	}{
		{"ana.l", nil},
		{"leo_ec", nil},
		{"abc", nil},
		{"a2345678901234567890", nil},
		{"ab", ErrUsernameLength},
		{"a23456789012345678901", ErrUsernameLength},
		{"", ErrUsernameLength},
		{"Ana.L", ErrUsernameChars}, // callers normalize first
		{"ana-l", ErrUsernameChars},
		{"ana l", ErrUsernameChars},
		{"joão", ErrUsernameChars},
		{"ana@ufes", ErrUsernameChars},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if err := ValidateUsername(tt.in); !errors.Is(err, tt.want) {
				t.Errorf("ValidateUsername(%q) = %v, want %v", tt.in, err, tt.want)
			}
		})
	}
}

func TestNormalizeUsername(t *testing.T) {
	for in, want := range map[string]string{" Ana.L ": "ana.l", "LEO_EC": "leo_ec", "bia.m": "bia.m"} {
		if got := NormalizeUsername(in); got != want {
			t.Errorf("NormalizeUsername(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidatePassword(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want error
	}{
		{"10 characters", "abcdefghij", nil},
		{"spaces count", "  abc  def ", nil},
		{"accents count as one character", "çãéíóúâêôà", nil},
		{"9 characters", "abcdefghi", ErrPasswordShort},
		{"empty", "", ErrPasswordShort},
		{"72 bytes", strings.Repeat("a", 72), nil},
		{"73 bytes would be truncated by bcrypt", strings.Repeat("a", 73), ErrPasswordLong},
		{"37 two-byte characters are 74 bytes", strings.Repeat("ç", 37), ErrPasswordLong},
		{"invalid UTF-8", "abcdefghij\xff", ErrPasswordInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidatePassword(tt.in); !errors.Is(err, tt.want) {
				t.Errorf("ValidatePassword = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestHashAndCheck(t *testing.T) {
	const pw = "senha-de-teste-1"
	hash, err := fast.Hash(pw)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(hash, pw) {
		t.Fatal("hash contains the password")
	}
	tests := []struct {
		name string
		pw   string
		want bool
	}{
		{"right password", pw, true},
		{"wrong password", "senha-de-teste-2", false},
		{"different case", strings.ToUpper(pw), false},
		{"trailing space", pw + " ", false},
		// Issue #39: over 72 bytes bcrypt cannot match, and it must not be an
		// error (a login form would answer 500).
		{"over 72 bytes", strings.Repeat("a", 80), false},
		{"right password padded past 72 bytes", pw + strings.Repeat("x", 70), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, err := fast.Check(hash, tt.pw)
			if err != nil {
				t.Fatal(err)
			}
			if ok != tt.want {
				t.Errorf("Check = %v, want %v", ok, tt.want)
			}
		})
	}

	// Two hashes of the same password differ (random salt).
	other, err := fast.Hash(pw)
	if err != nil {
		t.Fatal(err)
	}
	if other == hash {
		t.Error("two hashes of the same password are equal")
	}
}

func TestHashRejectsInvalidPassword(t *testing.T) {
	if _, err := fast.Hash("curta"); !errors.Is(err, ErrPasswordShort) {
		t.Errorf("Hash(short) = %v, want ErrPasswordShort", err)
	}
}

func TestCheckMalformedHash(t *testing.T) {
	ok, err := fast.Check("not-a-bcrypt-hash", "senha-de-teste-1")
	if ok || err == nil {
		t.Errorf("Check(malformed) = %v, %v; want false and an error", ok, err)
	}
}

func TestDefaultCostAndRehash(t *testing.T) {
	var h Hasher // zero value: DefaultCost
	hash, err := h.Hash("senha-de-teste-1")
	if err != nil {
		t.Fatal(err)
	}
	if c, err := bcrypt.Cost([]byte(hash)); err != nil || c != DefaultCost {
		t.Errorf("cost = %d, %v; want %d", c, err, DefaultCost)
	}
	if h.NeedsRehash(hash) {
		t.Error("a fresh hash needs rehash")
	}
	old, err := fast.Hash("senha-de-teste-1")
	if err != nil {
		t.Fatal(err)
	}
	if !h.NeedsRehash(old) {
		t.Error("a hash with a lower cost does not need rehash")
	}
	if !h.NeedsRehash("garbage") {
		t.Error("a malformed hash does not need rehash")
	}
}

func TestCheckMissingUsesARealHash(t *testing.T) {
	fast.CheckMissing("qualquer-senha") // must not panic
	d := fast.dummy()
	if c, err := bcrypt.Cost([]byte(d)); err != nil || c != fast.Cost {
		t.Errorf("dummy hash cost = %d, %v; want %d (same work as a real check)", c, err, fast.Cost)
	}
	if fast.dummy() != d {
		t.Error("dummy hash is recomputed on every call")
	}
}
