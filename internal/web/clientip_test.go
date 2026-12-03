package web

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func TestRealIP(t *testing.T) {
	caddy := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("10.0.0.0/8")}
	tests := []struct {
		name    string
		remote  string
		xff     []string
		trusted []netip.Prefix
		want    string
	}{
		{"no proxy configured: the header is ignored", "203.0.113.7:5000", []string{"198.51.100.1"}, nil, "203.0.113.7"},
		{"request not from a trusted proxy: forged header ignored", "203.0.113.7:5000", []string{"198.51.100.1"}, caddy, "203.0.113.7"},
		{"from the proxy: the client it saw", "127.0.0.1:41000", []string{"198.51.100.1"}, caddy, "198.51.100.1"},
		{"client forged a hop before the proxy: the proxy's view wins", "127.0.0.1:41000", []string{"6.6.6.6, 198.51.100.1"}, caddy, "198.51.100.1"},
		{"two trusted hops", "127.0.0.1:41000", []string{"198.51.100.1, 10.1.2.3"}, caddy, "198.51.100.1"},
		{"several headers are one list", "127.0.0.1:41000", []string{"6.6.6.6", "198.51.100.1"}, caddy, "198.51.100.1"},
		{"from the proxy without the header", "127.0.0.1:41000", nil, caddy, "127.0.0.1"},
		{"garbage in the header: do not trust it", "127.0.0.1:41000", []string{"6.6.6.6, not-an-ip"}, caddy, "127.0.0.1"},
		{"every hop is a proxy: the first one", "127.0.0.1:41000", []string{"10.0.0.5, 10.0.0.6"}, caddy, "10.0.0.5"},
		{"IPv6 client", "127.0.0.1:41000", []string{"2001:db8::1"}, caddy, "2001:db8::1"},
		{"remote without port", "203.0.113.7", nil, caddy, "203.0.113.7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := realIP(tt.remote, tt.xff, tt.trusted); got != tt.want {
				t.Errorf("realIP = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoginCountsTheRealIPBehindTheProxy(t *testing.T) {
	f := newLoginFixture(t)
	f.srv.trustedProxies = []netip.Prefix{netip.MustParsePrefix("192.0.2.10/32")} // the fixture's testIP plays the proxy
	cookie, tok := f.openLogin(t)
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(url.Values{"csrf_token": {tok}, "username": {"ana.l"}, "password": {"errada-123456"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-For", "6.6.6.6, 198.51.100.23")
	req.RemoteAddr = testIP + ":443"
	req.AddCookie(cookie)
	f.srv.ServeHTTP(httptest.NewRecorder(), req)
	if len(f.byIP.fails) != 1 || f.byIP.fails[0] != "ip:198.51.100.23" {
		t.Errorf("IP failures = %v, want the client behind the proxy (198.51.100.23)", f.byIP.fails)
	}
}

func TestLimitAddr(t *testing.T) {
	tests := []struct {
		name, ip, want string
	}{
		{"IPv4 counts whole", "198.51.100.23", "198.51.100.23"},
		{"IPv4-mapped IPv6 counts as IPv4", "::ffff:198.51.100.23", "198.51.100.23"},
		{"IPv6 counts by /64", "2001:db8:1:2:aaaa:bbbb:cccc:dddd", "2001:db8:1:2::/64"},
		{"another address of the same /64", "2001:db8:1:2::1", "2001:db8:1:2::/64"},
		{"the next /64 is another key", "2001:db8:1:3::1", "2001:db8:1:3::/64"},
		{"zone dropped", "fe80::1%eth0", "fe80::/64"},
		{"not an address: as is", "not-an-ip", "not-an-ip"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := limitAddr(tt.ip); got != tt.want {
				t.Errorf("limitAddr(%q) = %q, want %q", tt.ip, got, tt.want)
			}
		})
	}
}

func TestLoginCountsAnIPv6ClientByItsSlash64(t *testing.T) {
	f := newLoginFixture(t)
	for _, addr := range []string{"[2001:db8:1:2::1]:443", "[2001:db8:1:2:ffff::9]:443"} {
		cookie, tok := f.openLogin(t)
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(url.Values{"csrf_token": {tok}, "username": {"ana.l"}, "password": {"errada-123456"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = addr
		req.AddCookie(cookie)
		f.srv.ServeHTTP(httptest.NewRecorder(), req)
	}
	want := []string{"ip:2001:db8:1:2::/64", "ip:2001:db8:1:2::/64"}
	if len(f.byIP.fails) != 2 || f.byIP.fails[0] != want[0] || f.byIP.fails[1] != want[1] {
		t.Errorf("IP failures = %v, want %v (one key for the whole /64)", f.byIP.fails, want)
	}
}
