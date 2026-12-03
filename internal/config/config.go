// Package config loads the application settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shoui000/ruboxd/internal/meals"
)

// Config holds every setting documented in docs/SPEC.md §10.
type Config struct {
	Addr          string         // RUBOXD_ADDR
	DataDir       string         // RUBOXD_DATA_DIR
	SecureCookies bool           // RUBOXD_SECURE_COOKIES
	BaseURL       string         // RUBOXD_BASE_URL
	SourceURL     string         // RUBOXD_SOURCE_URL
	InviteTTL     time.Duration  // RUBOXD_INVITE_TTL
	ScrapeEnabled bool           // RUBOXD_SCRAPE_ENABLED
	MealOpens     meals.Schedule // RUBOXD_MEAL_OPENS
	// TrustedProxies are the reverse proxies (IPs or CIDRs) whose
	// X-Forwarded-For header is believed; empty means none.
	TrustedProxies []netip.Prefix // RUBOXD_TRUSTED_PROXIES
	// BackupEvery is how often serve copies the database to
	// DataDir/backups; 0 turns the copies off.
	BackupEvery time.Duration // RUBOXD_BACKUP_INTERVAL
	BackupKeep  int           // RUBOXD_BACKUP_KEEP: copies kept, at least 1
}

// Defaults returns the configuration used when no variable is set.
func Defaults() Config {
	return Config{
		Addr:          ":8080",
		DataDir:       "/data",
		SecureCookies: true,
		BaseURL:       "",
		SourceURL:     "https://github.com/shoui000/ruboxd",
		InviteTTL:     14 * 24 * time.Hour,
		ScrapeEnabled: true,
		MealOpens:     meals.DefaultSchedule(),
		BackupEvery:   24 * time.Hour,
		BackupKeep:    7,
	}
}

// Load reads the configuration through getenv (usually os.Getenv), so tests
// never touch the real environment. Unset or empty variables keep their defaults.
func Load(getenv func(string) string) (Config, error) {
	c := Defaults()
	var errs []error

	str := func(name string, dst *string) {
		if v := getenv(name); v != "" {
			*dst = v
		}
	}
	boolean := func(name string, dst *bool) {
		if v := getenv(name); v != "" {
			b, err := strconv.ParseBool(v)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: invalid boolean %q", name, v))
				return
			}
			*dst = b
		}
	}

	str("RUBOXD_ADDR", &c.Addr)
	str("RUBOXD_DATA_DIR", &c.DataDir)
	boolean("RUBOXD_SECURE_COOKIES", &c.SecureCookies)
	str("RUBOXD_BASE_URL", &c.BaseURL)
	str("RUBOXD_SOURCE_URL", &c.SourceURL)
	boolean("RUBOXD_SCRAPE_ENABLED", &c.ScrapeEnabled)

	if v := getenv("RUBOXD_INVITE_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("RUBOXD_INVITE_TTL: invalid duration %q", v))
		case d <= 0:
			errs = append(errs, fmt.Errorf("RUBOXD_INVITE_TTL: must be positive, got %s", v))
		default:
			c.InviteTTL = d
		}
	}

	if v := getenv("RUBOXD_BACKUP_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("RUBOXD_BACKUP_INTERVAL: invalid duration %q", v))
		case d < 0:
			errs = append(errs, fmt.Errorf("RUBOXD_BACKUP_INTERVAL: must not be negative, got %s", v))
		case d > 0 && d < time.Minute:
			errs = append(errs, fmt.Errorf("RUBOXD_BACKUP_INTERVAL: at least 1m (or 0 to turn off), got %s", v))
		default:
			c.BackupEvery = d
		}
	}

	if v := getenv("RUBOXD_BACKUP_KEEP"); v != "" {
		n, err := strconv.Atoi(v)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("RUBOXD_BACKUP_KEEP: invalid number %q", v))
		case n < 1:
			errs = append(errs, fmt.Errorf("RUBOXD_BACKUP_KEEP: must be at least 1, got %d", n))
		default:
			c.BackupKeep = n
		}
	}

	if v := getenv("RUBOXD_MEAL_OPENS"); v != "" {
		s, err := meals.ParseSchedule(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("RUBOXD_MEAL_OPENS: %w", err))
		} else {
			c.MealOpens = s
		}
	}

	if v := getenv("RUBOXD_TRUSTED_PROXIES"); v != "" {
		ps, err := parseProxies(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("RUBOXD_TRUSTED_PROXIES: %w", err))
		} else {
			c.TrustedProxies = ps
		}
	}

	for _, u := range []struct{ name, value string }{
		{"RUBOXD_BASE_URL", c.BaseURL},
		{"RUBOXD_SOURCE_URL", c.SourceURL},
	} {
		if u.value == "" {
			continue
		}
		if err := checkURL(u.value); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", u.name, err))
		}
	}
	if c.SourceURL == "" {
		// AGPL-3.0 §13: users must always be offered the source code.
		errs = append(errs, errors.New("RUBOXD_SOURCE_URL: must not be empty"))
	}

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("load config: %w", errors.Join(errs...))
	}
	return c, nil
}

func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid http(s) URL %q", raw)
	}
	return nil
}

// parseProxies reads "127.0.0.1, 10.0.0.0/8, ::1": addresses or CIDRs.
func parseProxies(v string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(v, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if strings.Contains(p, "/") {
			prefix, err := netip.ParsePrefix(p)
			if err != nil {
				return nil, fmt.Errorf("invalid CIDR %q", p)
			}
			out = append(out, prefix.Masked())
			continue
		}
		a, err := netip.ParseAddr(p)
		if err != nil {
			return nil, fmt.Errorf("invalid address %q", p)
		}
		out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
	}
	return out, nil
}
