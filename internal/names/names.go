// Package names holds the strict validators for every CLI value, matching
// the "Accepted syntax" rules in specs/001-v1/spec.md §2. Validators only
// accept or reject: values are stored and compared exactly as given.
package names

import (
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

const (
	// MaxOrigins is the most origins one site may have.
	MaxOrigins = 20
	// MaxOriginLen is the longest allowed origin, in bytes.
	MaxOriginLen = 253
)

var (
	nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	// labelRE is one RFC 1123 hostname label: 1–63 of [a-z0-9-], no leading
	// or trailing hyphen.
	labelRE  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	digitsRE = regexp.MustCompile(`^[0-9]+$`)
	ipv4RE   = regexp.MustCompile(`^[0-9.]+$`)
	ipv6RE   = regexp.MustCompile(`^[0-9a-f:.]+$`)
	pathRE   = regexp.MustCompile(`^[\x20-\x7e]+$`)
	idRE     = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)
)

// Valid reports whether s is a valid site or module name.
func Valid(s string) bool { return nameRE.MatchString(s) }

// Path reports whether s is a non-empty path of printable ASCII.
func Path(s string) bool { return pathRE.MatchString(s) }

// AfterID parses an export cursor: a decimal integer from 0 to
// 9223372036854775807 with no sign and no leading zero.
func AfterID(s string) (int64, bool) {
	if !idRE.MatchString(s) {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}

// decimal parses a decimal integer in [lo, hi] with no sign and no leading
// zero.
func decimal(s string, lo, hi int) (int, bool) {
	if !digitsRE.MatchString(s) || len(s) > 5 || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n, n >= lo && n <= hi
}

// Port reports whether p is a decimal port 1–65535.
func Port(p string) bool {
	_, ok := decimal(p, 1, 65535)
	return ok
}

// Hostname reports whether h is a lowercase RFC 1123 hostname of at most 253
// bytes whose last label is not all digits.
func Hostname(h string) bool {
	if len(h) > 253 {
		return false
	}
	labels := strings.Split(h, ".")
	for _, l := range labels {
		if !labelRE.MatchString(l) {
			return false
		}
	}
	return !digitsRE.MatchString(labels[len(labels)-1])
}

// IPv4 parses a dotted quad of decimal octets without leading zeros.
func IPv4(s string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(s)
	return ip, ipv4RE.MatchString(s) && err == nil && ip.Is4()
}

// ipv6 parses an unbracketed lowercase IPv6 address without zone.
func ipv6(s string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(s)
	return ip, ipv6RE.MatchString(s) && err == nil && ip.Is6()
}

// BracketedIPv6 parses "[" IPv6 "]" with lowercase hex and no zone.
func BracketedIPv6(s string) (netip.Addr, bool) {
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return netip.Addr{}, false
	}
	return ipv6(s[1 : len(s)-1])
}

// Host reports whether h is a hostname, IPv4, or bracketed IPv6.
func Host(h string) bool {
	_, v4 := IPv4(h)
	_, v6 := BracketedIPv6(h)
	return v4 || v6 || Hostname(h)
}

// splitPort splits host[:port]. A trailing "]" means a bracketed IPv6
// without port.
func splitPort(s string) (host, port string, hasPort bool) {
	i := strings.LastIndexByte(s, ':')
	if i < 0 || strings.HasSuffix(s, "]") {
		return s, "", false
	}
	return s[:i], s[i+1:], true
}

// HostPort reports whether s is <host>[:<port>].
func HostPort(s string) bool {
	host, port, hasPort := splitPort(s)
	return Host(host) && (!hasPort || Port(port))
}

// HostList reports whether s is one or more HostPort entries separated by
// single commas, and returns them.
func HostList(s string) ([]string, bool) {
	entries := strings.Split(s, ",")
	for _, e := range entries {
		if !HostPort(e) {
			return nil, false
		}
	}
	return entries, true
}

// Origin reports whether s is http://<host>[:<port>] or
// https://<host>[:<port>] without the scheme's default port, at most
// MaxOriginLen bytes.
func Origin(s string) bool {
	defaultPort := ""
	rest, ok := strings.CutPrefix(s, "https://")
	if ok {
		defaultPort = "443"
	} else if rest, ok = strings.CutPrefix(s, "http://"); ok {
		defaultPort = "80"
	}
	_, port, _ := splitPort(rest)
	return ok && len(s) <= MaxOriginLen && HostPort(rest) && port != defaultPort
}

// PublicURL reports whether s is https://<host>[:<port>].
func PublicURL(s string) bool {
	rest, ok := strings.CutPrefix(s, "https://")
	return ok && HostPort(rest)
}

// PublicAddr reports whether s is <host>:<port> with host an IPv4, a
// bracketed IPv6, or localhost.
func PublicAddr(s string) bool {
	host, port, hasPort := splitPort(s)
	_, v4 := IPv4(host)
	_, v6 := BracketedIPv6(host)
	return hasPort && Port(port) && (v4 || v6 || host == "localhost")
}

// StatusAddr parses <host>:<port> with host an IPv4 address in 127.0.0.0/8,
// [::1], or a bracketed IPv4-mapped IPv6 address in 127.0.0.0/8. The mapped
// form is returned unmapped, so it is bound as IPv4 loopback.
func StatusAddr(s string) (netip.AddrPort, bool) {
	host, port, hasPort := splitPort(s)
	n, ok := decimal(port, 1, 65535)
	if !hasPort || !ok {
		return netip.AddrPort{}, false
	}
	if host == "[::1]" {
		return netip.AddrPortFrom(netip.IPv6Loopback(), uint16(n)), true
	}
	ip, ok := IPv4(host)
	if !ok {
		if ip, ok = BracketedIPv6(host); ok && ip.Is4In6() {
			ip = ip.Unmap()
		}
	}
	return netip.AddrPortFrom(ip, uint16(n)), ok && ip.Is4() && loopback4.Contains(ip)
}

var loopback4 = netip.MustParsePrefix("127.0.0.0/8")

// CIDRList parses one or more CIDRs separated by single commas: an IPv4 or
// unbracketed IPv6 address, "/", and a decimal prefix with no leading zero
// and no host bits set.
func CIDRList(s string) ([]netip.Prefix, bool) {
	var out []netip.Prefix
	for _, c := range strings.Split(s, ",") {
		addr, bits, found := strings.Cut(c, "/")
		ip, ok := IPv4(addr)
		if !ok {
			ip, ok = ipv6(addr)
		}
		_, validBits := decimal(bits, 0, ip.BitLen())
		if !found || !ok || !validBits {
			return nil, false
		}
		p, err := netip.ParsePrefix(c)
		if err != nil || p.Masked() != p {
			return nil, false
		}
		out = append(out, p)
	}
	return out, true
}
