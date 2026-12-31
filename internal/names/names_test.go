package names

import (
	"strings"
	"testing"
)

var (
	label63 = strings.Repeat("a", 63)
	label64 = strings.Repeat("a", 64)
	host253 = strings.Repeat("a.", 126) + "a"
	host254 = strings.Repeat("a.", 126) + "aa"
)

// check runs fn over good values (want true) and bad values (want false).
func check(t *testing.T, fn func(string) bool, good, bad []string) {
	t.Helper()
	for _, v := range good {
		if !fn(v) {
			t.Errorf("%q rejected, want accepted", v)
		}
	}
	for _, v := range bad {
		if fn(v) {
			t.Errorf("%q accepted, want rejected", v)
		}
	}
}

// Values that are never valid hosts, shared by several tables.
var nonASCII = []string{"İ.example", "bäckerei.example", "ｌocalhost", "florists.example\u202e", "\u00a0localhost"}

func TestName(t *testing.T) {
	check(t, Valid,
		[]string{"a", "0", "barbershops", "print-shops", "bakery-2", "9-", strings.Repeat("a", 32)},
		[]string{"", "-a", "A", "Bakery", "florist_s", "a.b", "a/b", "..", strings.Repeat("a", 33), "café", "a b", " a", "a\n"})
}

func TestPath(t *testing.T) {
	check(t, Path,
		[]string{"./js-server.db", "/var/lib/js server/db", "x", "~!@#$%^&*()_+{}|:<>?`-=[]\\;',./\""},
		[]string{"", "a\x00b", "a\nb", "a\tb", "\x7f", "bäckerei.db", "a\u202eb", "db\r"})
}

func TestAfterID(t *testing.T) {
	for s, want := range map[string]int64{
		"0": 0, "1": 1, "42": 42, "1000000": 1000000, "9223372036854775807": 9223372036854775807,
	} {
		if n, ok := AfterID(s); !ok || n != want {
			t.Errorf("AfterID(%q) = %d %v, want %d", s, n, ok, want)
		}
	}
	for _, s := range []string{"", "00", "01", "007", "-1", "-0", "+1", " 1", "1 ", "1\n", "\n1", "1.0", "1e3", "0x10",
		"1_000", "9223372036854775808", "18446744073709551616", "99999999999999999999", "١", "１", "abc", "1,2", "\u202e1"} {
		if n, ok := AfterID(s); ok {
			t.Errorf("AfterID(%q) = %d, want rejected", s, n)
		}
	}
}

func TestPort(t *testing.T) {
	check(t, Port,
		[]string{"1", "80", "8081", "65535"},
		[]string{"", "0", "00", "080", "65536", "99999", "100000", "+80", "-1", "abc", "8 0", " 80", "8o", "0x50", "８０", "1e3"})
}

func TestHostname(t *testing.T) {
	check(t, Hostname,
		[]string{"localhost", "a", "florists.example", "phone-host.tailnet.ts.net", "xn--bckerei-cxa.example",
			"123.example", "1-2.example", label63 + ".example", host253, "a.b2"},
		append([]string{"", ".", "Florists.example", "LOCALHOST", "bad host", " florists.example", "florists.example\t",
			"-florists.example", "florists-.example", "florists.-example", "florists..example",
			".florists.example", "florists.example.", "florists_one.example", label64 + ".example", host254,
			"florists.example:80", "user@florists.example", "%6cocalhost", "florists%2eexample", "florists.example/x",
			"127.0.0.1", "123", "1.2.3", "a.123", "127.000.0.1", "[::1]"}, nonASCII...))
}

func TestIPv4(t *testing.T) {
	check(t, func(s string) bool { _, ok := IPv4(s); return ok },
		[]string{"0.0.0.0", "127.0.0.1", "192.0.2.255", "255.255.255.255"},
		[]string{"", "127.0.0.01", "127.000.0.1", "01.2.3.4", "256.0.0.1", "1.2.3", "1.2.3.4.5", "1.2.3.4 ",
			"+1.2.3.4", "::1", "::ffff:127.0.0.1", "127.0.0.1%lo", "１.2.3.4", "0x7f.0.0.1"})
}

func TestBracketedIPv6(t *testing.T) {
	check(t, func(s string) bool { _, ok := BracketedIPv6(s); return ok },
		[]string{"[::1]", "[::]", "[2001:db8::1]", "[2001:db8:0::1]", "[0:0:0:0:0:0:0:1]", "[::ffff:127.0.0.1]",
			"[::ffff:7f00:1]", "[fe80::1]"},
		[]string{"", "[]", "::1", "[::1", "::1]", "[[::1]]", "[2001:DB8::1]", "[::FFFF:127.0.0.1]",
			"[::1%lo]", "[::1%bad host]", "[fe80::1%25eth0]", "[127.0.0.1]", "[florists.example]",
			"[::ffff:127.000.0.1]", "[ ::1]", "[::１]", "[1:2:3:4:5:6:7:8:9]"})
}

func TestHostPort(t *testing.T) {
	check(t, HostPort,
		[]string{"localhost", "localhost:8081", "127.0.0.2:8081", "[::1]", "[::1]:8081", "[2001:db8:0::1]:443",
			"[0:0:0:0:0:0:0:1]:8081", "phone-host.tailnet.ts.net:443", "florists.example", label63 + ".example:65535",
			"bakeries.example:1", "[::ffff:127.0.0.1]:8081", host253 + ":80"},
		append([]string{"", ":8081", "localhost:", "localhost:abc", "localhost:0", "localhost:08081", "localhost:65536",
			"localhost:+80", "localhost:8081:8081", "bad host:8080", "bad host", "[]:8080", "[]",
			"[::1%bad host]:8081", "[::1%lo]:8081", "[::1%lo]", "[::1]:abc", "[::1]8081", "[::1]x:80",
			"::1", "::1:8081", "[::1:8081", "[127.0.0.1]:8081", "[florists.example]:8081",
			"-florists.example:8081", "florists-.example", label64 + ".example", label64 + ".example:8081",
			host254, "Florists.example:8081", "user@localhost:8081", "%6cocalhost:8081", "florists.example/x",
			"florists_one.example:8081", "florists.example.:8081", "a[b]:80", "LOCALHOST:8081", "İ.example:443"}, nonASCII...))
}

func TestHostList(t *testing.T) {
	check(t, func(s string) bool { _, ok := HostList(s); return ok },
		[]string{"localhost", "phone-host.tailnet.ts.net,127.0.0.2:9", "localhost:8081,[::1]:8081,127.0.0.1:8081"},
		[]string{"", ",", "a,,b", "a,", ",a", "localhost:8081, [::1]:8081", "localhost:8081 ,[::1]:8081",
			"localhost:8081;[::1]:8081", "localhost:8081,localhost:abc", " localhost:8081", "Phone-Host.tailnet.ts.net"})
	if got, _ := HostList("[0:0:0:0:0:0:0:1]:8081,localhost"); got[0] != "[0:0:0:0:0:0:0:1]:8081" || got[1] != "localhost" {
		t.Errorf("HostList changed the entries: %q", got)
	}
}

func TestOrigin(t *testing.T) {
	check(t, Origin,
		[]string{"https://barbershops.example", "http://bakeries.example", "https://florists.example:8443",
			"http://bakeries.example:443", "https://bakeries.example:80", "http://localhost:8000",
			"http://127.0.0.1:3000", "http://[::1]:3000", "https://[2001:db8::1]", "https://xn--bckerei-cxa.example",
			"https://" + strings.Repeat("a.", 119) + "example"},
		append([]string{"", "null", "*", "barbershops.example", "//barbershops.example", "ftp://barbershops.example",
			"https://", "https:///x", "HTTPS://barbershops.example", "Https://barbershops.example",
			"https://Barbershops.example", "https://[2001:DB8::1]",
			"https://bakeries.example:443", "http://bakeries.example:80", "https://barbershops.example/",
			"https://user@barbershops.example", "https://user:pw@barbershops.example",
			"https://barbershops.example/path", "https://barbershops.example/?", "https://barbershops.example?x=1",
			"https://barbershops.example#x", "https://barbershops.example:", "https://barbershops.example:0",
			"https://barbershops.example:65536", "https://barbershops.example:08080", "https://barbers hops.example",
			"https://barbershops.example\x1b", "https://bar%62ershops.example", "https://printshops.example.",
			"https://[fe80::1%25eth0]", "https:barbershops.example", "https://[bakery.example]", "https://[127.0.0.1]",
			"https://[::1", "https://::1", "https://" + strings.Repeat("a.", 119) + "examples",
			"https://barbershops.example\\@evil.example", "https://shop_one.printshops.example",
			"https://-printshops.example", "https://printshops-.example", "https://" + label64 + ".example",
			"https://[::1%25bad host]:8081", "https://bad host:8080", "https://[]:8080", "https://localhost:abc",
			"https://[::1]:08080", " https://barbershops.example", "https://barbershops.example ",
			"https://İ.example", "https://ｂakeries.example"}, prefixAll("https://", nonASCII)...))
}

func TestPublicURL(t *testing.T) {
	check(t, PublicURL,
		[]string{"https://js.example.com", "https://js.example.com:8443", "https://js.example.com:443",
			"https://[2001:db8::1]:8443", "https://127.0.0.1"},
		append([]string{"", "http://js.example.com", "js.example.com", "https://js.example.com/x",
			"https://js.example.com?x=1", "https://js.example.com#x", "https://user@js.example.com",
			"https://js.example.com/", "https://[js.example.com]", "https://js.example.com:abc",
			"https://JS.example.com", "HTTPS://js.example.com", "https://İ.example"}, prefixAll("https://", nonASCII)...))
}

func TestPublicAddr(t *testing.T) {
	check(t, PublicAddr,
		[]string{"127.0.0.1:8080", "0.0.0.0:80", "[::]:80", "[::1]:8080", "[::ffff:127.0.0.1]:8081",
			"localhost:8080", "192.0.2.1:65535"},
		[]string{"", "8080", ":", ":8080", "127.0.0.1", "127.0.0.1:", "127.0.0.1:0", "127.0.0.1:08080",
			"127.0.0.1:abc", "127.0.0.1:65536", "127.0.0.1:+80", "127.0.0.1:-1", "localhost:abc", "bad host:8080",
			"[]:8080", "[]:", "[::1%bad host]:8081", "[::1%lo]:8081", "[fe80::1%eth0]:8080", "::1:8080",
			"[::1:8080", "[::1]", "[127.0.0.1]:8080", "[localhost]:8080", "LOCALHOST:8080", "[::FFFF:7f00:1]:80",
			"bakeries.example:8080", "-bakeries.example:8080", label64 + ".example:8080",
			"127.0.0.1%lo:8080", " 127.0.0.1:8080", "127.0.0.1:8080 ", "127.0.0.01:8080", "İ:8080"})
}

func TestStatusAddr(t *testing.T) {
	accepted := map[string]string{
		"127.0.0.1:8081":          "127.0.0.1:8081",
		"127.0.0.2:8081":          "127.0.0.2:8081",
		"127.255.255.255:1":       "127.255.255.255:1",
		"[::1]:8081":              "[::1]:8081",
		"[::ffff:127.0.0.1]:8081": "127.0.0.1:8081",
		"[::ffff:7f00:1]:8081":    "127.0.0.1:8081",
		"[::ffff:7f00:2]:8081":    "127.0.0.2:8081",
	}
	for in, want := range accepted {
		if got, ok := StatusAddr(in); !ok || got.String() != want {
			t.Errorf("StatusAddr(%q) = %v, %v; want %s", in, got, ok, want)
		}
	}
	check(t, func(s string) bool { _, ok := StatusAddr(s); return ok }, nil,
		[]string{"", "0.0.0.0:8081", "[::]:8081", ":8081", "localhost:8081", "10.0.0.5:8081",
			"100.101.102.103:8081", "203.0.113.5:8081", "128.0.0.1:8081", "[fe80::1]:8081", "[::2]:8081",
			"[0:0:0:0:0:0:0:1]:8081", "[::ffff:10.0.0.5]:8081", "[::FFFF:127.0.0.1]:8081", "[::ffff:7F00:1]:8081",
			"127.0.0.1", "127.0.0.1:", "127.0.0.1:http", "127.0.0.1:70000", "127.0.0.1:0", "127.0.0.1:08081",
			"127.0.0.1:+80", "127.0.0.01:8081", "[::1%lo]:8081", "[::1%bad host]:8081",
			"[::ffff:127.0.0.1%lo]:8081", "[127.0.0.1]:8081", "::1:8081", "[]:8081", "[::1]", "١٢٧.0.0.1:8081"})
}

func TestCIDRList(t *testing.T) {
	check(t, func(s string) bool { _, ok := CIDRList(s); return ok },
		[]string{"127.0.0.1/32", "10.0.0.0/8", "0.0.0.0/0", "127.0.0.1/32,::1/128", "2001:db8::/32", "::/0",
			"fe80::/10,192.168.0.0/16", "::ffff:127.0.0.0/104"},
		[]string{"", ",", "10.0.0.0/8,", ",10.0.0.0/8", "10.0.0.0/8, ::1/128", "10.0.0.1", "10.1.2.3/8",
			"10.0.0.0/33", "::/129", "10.0.0.0/08", "10.0.0.0/+8", "10.0.0.0/", "/8", "10.0.0.0/8/8",
			"fe80::/10%eth0", "fe80::%eth0/10", "[::1]/128", "2001:DB8::/32", "printshops", "printshops.example/32",
			"010.0.0.0/8", "::1/128 ", " 10.0.0.0/8", "10.0.0.0/٨"})
	got, _ := CIDRList("127.0.0.1/32,::1/128")
	if len(got) != 2 || got[0].String() != "127.0.0.1/32" || got[1].String() != "::1/128" {
		t.Errorf("CIDRList = %v", got)
	}
}

func prefixAll(prefix string, values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = prefix + v
	}
	return out
}
