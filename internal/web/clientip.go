package web

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// clientIP is the address of the person behind the request, for the rate
// limits (SPEC §7). Behind a trusted reverse proxy (RUBOXD_TRUSTED_PROXIES)
// it comes from X-Forwarded-For; otherwise it is the connection's address.
func (s *Server) clientIP(r *http.Request) string {
	return realIP(r.RemoteAddr, r.Header.Values("X-Forwarded-For"), s.trustedProxies)
}

// ipKey is the rate limit key of the request's client (SPEC §7).
func (s *Server) ipKey(r *http.Request) string {
	return "ip:" + limitAddr(s.clientIP(r))
}

// limitAddr is the part of an address the rate limits count: a whole IPv4
// address, but only the /64 of an IPv6 one. A single subscriber usually gets
// a whole /64, so counting each address on its own would let one attacker
// spread failures over countless keys and fill the limiter.
func limitAddr(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap()
	if a.Is4() {
		return a.String()
	}
	p, err := a.WithZone("").Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}

// realIP trusts X-Forwarded-For only when the connection comes from a
// trusted proxy, and reads it from the right: each proxy appends the address
// it saw, so the first address that is not a trusted proxy is the client.
// Anything a client writes in the header itself sits to the left of that
// and is ignored. A malformed entry stops the walk at the last trusted hop.
func realIP(remoteAddr string, xff []string, trusted []netip.Prefix) string {
	remote := remoteAddr
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		remote = host
	}
	addr, err := netip.ParseAddr(remote)
	if err != nil || !isTrusted(addr, trusted) {
		return remote
	}
	var hops []string
	for _, h := range xff {
		for _, part := range strings.Split(h, ",") {
			if p := strings.TrimSpace(part); p != "" {
				hops = append(hops, p)
			}
		}
	}
	client := remote
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(hops[i])
		if err != nil {
			return client // cannot tell who is behind a malformed hop
		}
		client = a.Unmap().String()
		if !isTrusted(a, trusted) {
			return client
		}
	}
	return client
}

func isTrusted(a netip.Addr, trusted []netip.Prefix) bool {
	a = a.Unmap()
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
