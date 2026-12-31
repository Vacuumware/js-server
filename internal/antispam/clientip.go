package antispam

import (
	"net/http"
	"net/netip"
	"strings"
)

// ClientIP derives the rate-limit key for a request. The client-IP header is
// read only when the direct TCP peer is inside a trusted proxy prefix;
// otherwise the peer's own address is used and headers are ignored. IPv6
// addresses are keyed by their /64. ok is false when no valid address can
// be derived.
type ClientIP struct {
	Trusted []netip.Prefix
	// Header is "CF-Connecting-IP" or "X-Forwarded-For".
	Header string
}

// Key returns the rate-limit key for r.
func (c ClientIP) Key(r *http.Request) (string, bool) {
	peerPort, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return "", false
	}
	ip := peerPort.Addr().Unmap()
	if c.trusted(ip) {
		if ip, err = c.fromHeader(r.Header); err != nil {
			return "", false
		}
	}
	return rateKey(ip), true
}

// trusted reports whether ip, which is already unmapped, is inside a trusted
// prefix. IPv4-mapped prefixes are unmapped too, so ::ffff:7f00:1/128 matches
// the same peers as 127.0.0.1/32.
func (c ClientIP) trusted(ip netip.Addr) bool {
	for _, p := range c.Trusted {
		if unmapPrefix(p).Contains(ip) {
			return true
		}
	}
	return false
}

// unmapPrefix converts an IPv4-mapped IPv6 prefix to its IPv4 form. A valid
// prefix whose address is IPv4-mapped always has at least 96 bits, because
// the ::ffff: marker would otherwise be host bits; shorter ones are returned
// unchanged.
func unmapPrefix(p netip.Prefix) netip.Prefix {
	if !p.Addr().Is4In6() || p.Bits() < 96 {
		return p
	}
	return netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
}

type headerError struct{}

func (headerError) Error() string { return "client ip header missing or invalid" }

// fromHeader reads the configured header. CF-Connecting-IP must be exactly
// one valid IP. X-Forwarded-For values are joined and walked right to left,
// skipping trusted hops; the first other entry must be a valid IP.
func (c ClientIP) fromHeader(h http.Header) (netip.Addr, error) {
	values := h.Values(c.Header)
	if c.Header != "X-Forwarded-For" {
		if len(values) != 1 {
			return netip.Addr{}, headerError{}
		}
		return parseIP(values[0])
	}
	if len(values) == 0 {
		return netip.Addr{}, headerError{}
	}
	hops := strings.Split(strings.Join(values, ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		ip, err := parseIP(strings.Trim(hops[i], " \t"))
		if err != nil {
			return netip.Addr{}, err
		}
		if !c.trusted(ip) {
			return ip, nil
		}
	}
	return netip.Addr{}, headerError{}
}

// parseIP accepts one IPv4 or IPv6 address without zone; IPv4-mapped IPv6
// is unmapped.
func parseIP(s string) (netip.Addr, error) {
	ip, err := netip.ParseAddr(s)
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}, headerError{}
	}
	return ip.Unmap(), nil
}

func rateKey(ip netip.Addr) string {
	if ip.Is4() {
		return ip.String()
	}
	p, _ := ip.Prefix(64)
	return p.String()
}
