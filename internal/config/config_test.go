package config

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/meals"
)

// sameSchedule compares meals.Schedule, whose fields are unexported.
var sameSchedule = cmp.Comparer(func(a, b meals.Schedule) bool { return a == b })

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoad(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want func(c *Config)
	}{
		{
			name: "no variables keeps the documented defaults",
			env:  nil,
			want: func(*Config) {},
		},
		{
			name: "empty values are treated as unset",
			env:  map[string]string{"RUBOXD_ADDR": "", "RUBOXD_SECURE_COOKIES": ""},
			want: func(*Config) {},
		},
		{
			name: "every variable overrides its default",
			env: map[string]string{
				"RUBOXD_ADDR":            "127.0.0.1:9000",
				"RUBOXD_DATA_DIR":        "/tmp/ruboxd",
				"RUBOXD_SECURE_COOKIES":  "false",
				"RUBOXD_BASE_URL":        "https://ru.example.org",
				"RUBOXD_SOURCE_URL":      "https://git.example.org/fork",
				"RUBOXD_INVITE_TTL":      "48h",
				"RUBOXD_SCRAPE_ENABLED":  "0",
				"RUBOXD_MEAL_OPENS":      "07:00,11:00,17:30",
				"RUBOXD_TRUSTED_PROXIES": "127.0.0.1, 10.0.0.0/8, ::1",
				"RUBOXD_BACKUP_INTERVAL": "6h",
				"RUBOXD_BACKUP_KEEP":     "14",
			},
			want: func(c *Config) {
				c.Addr = "127.0.0.1:9000"
				c.DataDir = "/tmp/ruboxd"
				c.SecureCookies = false
				c.BaseURL = "https://ru.example.org"
				c.SourceURL = "https://git.example.org/fork"
				c.InviteTTL = 48 * time.Hour
				c.ScrapeEnabled = false
				c.MealOpens, _ = meals.ParseSchedule("07:00,11:00,17:30")
				c.TrustedProxies = []netip.Prefix{
					netip.MustParsePrefix("127.0.0.1/32"),
					netip.MustParsePrefix("10.0.0.0/8"),
					netip.MustParsePrefix("::1/128"),
				}
				c.BackupEvery = 6 * time.Hour
				c.BackupKeep = 14
			},
		},
		{
			name: "backup interval 0 turns the copies off",
			env:  map[string]string{"RUBOXD_BACKUP_INTERVAL": "0"},
			want: func(c *Config) { c.BackupEvery = 0 },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(env(tt.env))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			want := Defaults()
			tt.want(&want)
			if diff := cmp.Diff(want, got, sameSchedule, cmp.Comparer(func(a, b netip.Prefix) bool { return a == b })); diff != "" {
				t.Errorf("config mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr []string
	}{
		{"invalid boolean", map[string]string{"RUBOXD_SECURE_COOKIES": "talvez"}, []string{"RUBOXD_SECURE_COOKIES"}},
		{"invalid duration", map[string]string{"RUBOXD_INVITE_TTL": "14 dias"}, []string{"RUBOXD_INVITE_TTL"}},
		{"non-positive duration", map[string]string{"RUBOXD_INVITE_TTL": "-1h"}, []string{"must be positive"}},
		{"backup interval not a duration", map[string]string{"RUBOXD_BACKUP_INTERVAL": "diário"}, []string{"RUBOXD_BACKUP_INTERVAL", "invalid duration"}},
		{"negative backup interval", map[string]string{"RUBOXD_BACKUP_INTERVAL": "-1h"}, []string{"must not be negative"}},
		{"backup interval under a minute", map[string]string{"RUBOXD_BACKUP_INTERVAL": "59s"}, []string{"at least 1m"}},
		{"backup keep not a number", map[string]string{"RUBOXD_BACKUP_KEEP": "sete"}, []string{"RUBOXD_BACKUP_KEEP", "invalid number"}},
		{"backup keep zero", map[string]string{"RUBOXD_BACKUP_KEEP": "0"}, []string{"at least 1"}},
		{"meal times out of order", map[string]string{"RUBOXD_MEAL_OPENS": "10:30,06:30,17:00"}, []string{"RUBOXD_MEAL_OPENS", "increasing"}},
		{"trusted proxy that is not an address", map[string]string{"RUBOXD_TRUSTED_PROXIES": "127.0.0.1, caddy"}, []string{"RUBOXD_TRUSTED_PROXIES", "caddy"}},
		{"trusted proxy with a bad CIDR", map[string]string{"RUBOXD_TRUSTED_PROXIES": "10.0.0.0/99"}, []string{"RUBOXD_TRUSTED_PROXIES"}},
		{"meal times missing one", map[string]string{"RUBOXD_MEAL_OPENS": "06:30,10:30"}, []string{"RUBOXD_MEAL_OPENS"}},
		{"base URL without scheme", map[string]string{"RUBOXD_BASE_URL": "ru.example.org"}, []string{"RUBOXD_BASE_URL"}},
		{"source URL with other scheme", map[string]string{"RUBOXD_SOURCE_URL": "ftp://example.org/x"}, []string{"RUBOXD_SOURCE_URL"}},
		{
			name:    "reports every problem at once",
			env:     map[string]string{"RUBOXD_SCRAPE_ENABLED": "sim", "RUBOXD_INVITE_TTL": "x"},
			wantErr: []string{"RUBOXD_SCRAPE_ENABLED", "RUBOXD_INVITE_TTL"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(env(tt.env))
			if err == nil {
				t.Fatal("Load: expected an error, got nil")
			}
			for _, w := range tt.wantErr {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not mention %q", err, w)
				}
			}
		})
	}
}

// The backup defaults are documented in docs/SPEC.md §10 and docs/deploy.md.
func TestBackupDefaults(t *testing.T) {
	c := Defaults()
	if c.BackupEvery != 24*time.Hour || c.BackupKeep != 7 {
		t.Errorf("BackupEvery, BackupKeep = %s, %d; want 24h, 7 as documented", c.BackupEvery, c.BackupKeep)
	}
}
