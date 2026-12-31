package antispam

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

var (
	key     = bytes.Repeat([]byte{7}, KeySize)
	issued  = time.UnixMilli(1_800_000_000_000)
	bakery  = "https://bakeries.example"
	florist = "https://florists.example"
)

func mustIssue(t *testing.T) string {
	t.Helper()
	tok, err := IssueToken(key, "bakeries", bakery, issued)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// forge builds a token with a valid MAC over arbitrary parts.
func forge(version, issuedStr, nonce, site, origin string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(version + "|" + site + "|" + origin + "|" + issuedStr + "|" + nonce))
	return version + "." + issuedStr + "." + nonce + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func TestNewKey(t *testing.T) {
	a, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewKey()
	if len(a) != KeySize || bytes.Equal(a, b) {
		t.Errorf("keys %x %x", a, b)
	}
}

func TestTokenValid(t *testing.T) {
	tok := mustIssue(t)
	parts := strings.Split(tok, ".")
	if len(parts) != 4 || parts[0] != "v1" || parts[1] != "1800000000000" || len(parts[2]) != 22 || len(parts[3]) != 43 {
		t.Fatalf("token shape %q", tok)
	}
	for _, age := range []time.Duration{TokenMinAge, time.Minute, TokenMaxAge} {
		got, err := VerifyToken(key, tok, "bakeries", bakery, issued.Add(age))
		if err != nil || got.Nonce != parts[2] || !got.Issued.Equal(issued) {
			t.Errorf("age %v: %+v %v", age, got, err)
		}
	}
	if other, _ := IssueToken(key, "bakeries", bakery, issued); other == tok {
		t.Error("two tokens share a nonce")
	}
}

func TestTokenRejected(t *testing.T) {
	tok := mustIssue(t)
	parts := strings.Split(tok, ".")
	now := issued.Add(time.Minute)
	nonce := parts[2]
	cases := map[string]struct {
		token, site, origin string
		at                  time.Time
	}{
		"too young":       {tok, "bakeries", bakery, issued.Add(TokenMinAge - time.Millisecond)},
		"expired":         {tok, "bakeries", bakery, issued.Add(TokenMaxAge + time.Millisecond)},
		"from the future": {tok, "bakeries", bakery, issued.Add(-time.Second)},
		"wrong site":      {tok, "florists", bakery, now},
		"wrong origin":    {tok, "bakeries", florist, now},
		"other key":       {tok, "bakeries", bakery, now},
		"tampered mac":    {parts[0] + "." + parts[1] + "." + parts[2] + "." + flip(parts[3]), "bakeries", bakery, now},
		"tampered issued": {parts[0] + ".1800000000001." + parts[2] + "." + parts[3], "bakeries", bakery, now},
		"tampered nonce":  {parts[0] + "." + parts[1] + "." + flip(parts[2]) + "." + parts[3], "bakeries", bakery, now},
		"wrong version":   {forge("v2", parts[1], nonce, "bakeries", bakery), "bakeries", bakery, now},
		"v2 prefix only":  {"v2" + tok[2:], "bakeries", bakery, now},
		"uppercase V1":    {"V1" + tok[2:], "bakeries", bakery, now},
		"empty":           {"", "bakeries", bakery, now},
		"three parts":     {parts[0] + "." + parts[1] + "." + parts[2], "bakeries", bakery, now},
		"five parts":      {tok + ".x", "bakeries", bakery, now},
		"leading zero":    {forge("v1", "0"+parts[1], nonce, "bakeries", bakery), "bakeries", bakery, now},
		"signed issued":   {forge("v1", "+"+parts[1], nonce, "bakeries", bakery), "bakeries", bakery, now},
		"negative issued": {forge("v1", "-1", nonce, "bakeries", bakery), "bakeries", bakery, now},
		"empty issued":    {forge("v1", "", nonce, "bakeries", bakery), "bakeries", bakery, now},
		"huge issued":     {forge("v1", "99999999999999999999", nonce, "bakeries", bakery), "bakeries", bakery, now},
		"short nonce":     {forge("v1", parts[1], nonce[:20], "bakeries", bakery), "bakeries", bakery, now},
		"padded nonce":    {forge("v1", parts[1], nonce+"==", "bakeries", bakery), "bakeries", bakery, now},
		"std b64 nonce":   {forge("v1", parts[1], "+/+/+/+/+/+/+/+/+/+/+w", "bakeries", bakery), "bakeries", bakery, now},
		"non-canonical":   {forge("v1", parts[1], nonce[:21]+"B", "bakeries", bakery), "bakeries", bakery, now},
		"short mac":       {parts[0] + "." + parts[1] + "." + parts[2] + "." + parts[3][:40], "bakeries", bakery, now},
		"space":           {" " + tok, "bakeries", bakery, now},
		"LF in mac":       {parts[0] + "." + parts[1] + "." + parts[2] + "." + parts[3][:20] + "\n" + parts[3][20:], "bakeries", bakery, now},
		"CR in mac":       {parts[0] + "." + parts[1] + "." + parts[2] + "." + parts[3][:20] + "\r" + parts[3][20:], "bakeries", bakery, now},
		"CRLF ends mac":   {tok + "\r\n", "bakeries", bakery, now},
		"LF starts mac":   {parts[0] + "." + parts[1] + "." + parts[2] + ".\n" + parts[3], "bakeries", bakery, now},
		"LF in nonce":     {forge("v1", parts[1], nonce[:10]+"\n"+nonce[10:], "bakeries", bakery), "bakeries", bakery, now},
		"CRLF ends nonce": {forge("v1", parts[1], nonce+"\r\n", "bakeries", bakery), "bakeries", bakery, now},
		"tab in mac":      {parts[0] + "." + parts[1] + "." + parts[2] + "." + parts[3][:20] + "\t" + parts[3][20:], "bakeries", bakery, now},
		"space in mac":    {parts[0] + "." + parts[1] + "." + parts[2] + "." + parts[3][:20] + " " + parts[3][20:], "bakeries", bakery, now},
	}
	for name, c := range cases {
		k := key
		if name == "other key" {
			k = bytes.Repeat([]byte{8}, KeySize)
		}
		if _, err := VerifyToken(k, c.token, c.site, c.origin, c.at); err == nil {
			t.Errorf("%s: token %q accepted", name, c.token)
		}
	}
}

// TestTokenExpires checks that the first invalid instant Expires reports
// matches VerifyToken, so a per-token counter outlives every valid use.
func TestTokenExpires(t *testing.T) {
	tok := mustIssue(t)
	got, err := VerifyToken(key, tok, "bakeries", bakery, issued.Add(TokenMaxAge))
	if err != nil {
		t.Fatalf("token at max age: %v", err)
	}
	exp := got.Expires()
	if !exp.After(issued.Add(TokenMaxAge)) {
		t.Errorf("Expires %v is not after the last valid instant", exp)
	}
	if _, err := VerifyToken(key, tok, "bakeries", bakery, exp); err == nil {
		t.Error("token accepted at Expires")
	}
	if _, err := VerifyToken(key, tok, "bakeries", bakery, exp.Add(-time.Nanosecond)); err != nil {
		t.Errorf("token rejected just before Expires: %v", err)
	}
}

// flip changes the first character of a base64url string.
func flip(s string) string {
	if s[0] == 'A' {
		return "B" + s[1:]
	}
	return "A" + s[1:]
}

func TestLimiterCountsAndWindows(t *testing.T) {
	l := NewLimiter(3, 10)
	t0 := time.Unix(1000, 0)
	for i := 1; i <= 4; i++ {
		if got := l.Allow("a", t0, t0.Add(time.Minute)); got != (i <= 3) {
			t.Errorf("event %d = %v", i, got)
		}
	}
	if !l.Allow("b", t0, t0.Add(time.Minute)) {
		t.Error("other key limited")
	}
	if l.Allow("a", t0.Add(59*time.Second), t0.Add(2*time.Minute)) {
		t.Error("window ended early")
	}
	if !l.Allow("a", t0.Add(time.Minute), t0.Add(2*time.Minute)) {
		t.Error("new window still limited")
	}
}

func TestLimiterFullMap(t *testing.T) {
	l := NewLimiter(5, 3)
	t0 := time.Unix(1000, 0)
	for _, k := range []string{"a", "b", "c"} {
		l.Allow(k, t0, t0.Add(time.Hour))
	}
	if l.Allow("d", t0, t0.Add(time.Hour)) {
		t.Error("full map with nothing expired accepted a new key")
	}
	for i := 0; i < 4; i++ {
		if !l.Allow("a", t0, t0.Add(time.Hour)) {
			t.Errorf("existing key refused on full map (event %d)", i+2)
		}
	}
	if l.Allow("a", t0, t0.Add(time.Hour)) {
		t.Error("existing key exceeded its limit")
	}
}

func TestLimiterSweepThrottling(t *testing.T) {
	l := NewLimiter(5, 3)
	t0 := time.Unix(1000, 0)
	l.Allow("a", t0, t0.Add(10*time.Second))
	l.Allow("b", t0, t0.Add(10*time.Second))
	l.Allow("c", t0, t0.Add(time.Hour))

	// First sweep is allowed: it frees the two expired keys.
	t1 := t0.Add(20 * time.Second)
	if !l.Allow("d", t1, t1.Add(10*time.Second)) || l.Len() != 2 {
		t.Fatalf("sweep did not free expired keys: len %d", l.Len())
	}
	l.Allow("e", t1, t1.Add(10*time.Second))

	// d and e expire, but no second sweep within a minute of the first.
	t2 := t1.Add(30 * time.Second)
	if l.Allow("f", t2, t2.Add(time.Hour)) {
		t.Error("swept again within a minute")
	}
	if l.Len() != 3 {
		t.Errorf("len = %d, want 3", l.Len())
	}

	// A minute after the first sweep, sweeping is allowed again.
	t3 := t1.Add(time.Minute)
	if !l.Allow("f", t3, t3.Add(time.Hour)) || l.Len() != 2 {
		t.Errorf("second sweep: len %d", l.Len())
	}
}

func TestLimiterConcurrent(t *testing.T) {
	l := NewLimiter(IPLimit, MaxKeys)
	t0 := time.Unix(1000, 0)
	done := make(chan bool)
	for g := 0; g < 8; g++ {
		go func() {
			for i := 0; i < 100; i++ {
				l.Allow(fmt.Sprint(i%7), t0, t0.Add(time.Minute))
			}
			done <- true
		}()
	}
	for g := 0; g < 8; g++ {
		<-done
	}
	if l.Len() != 7 {
		t.Errorf("len = %d", l.Len())
	}
}

func TestClientIP(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("10.0.0.0/8")}
	cf := ClientIP{Trusted: proxies, Header: "CF-Connecting-IP"}
	xff := ClientIP{Trusted: proxies, Header: "X-Forwarded-For"}
	none := ClientIP{Header: "CF-Connecting-IP"}
	mapped := []netip.Prefix{netip.MustParsePrefix("::ffff:7f00:1/128"), netip.MustParsePrefix("::ffff:10.0.0.0/104")}
	mappedCF := ClientIP{Trusted: mapped, Header: "CF-Connecting-IP"}
	mappedXFF := ClientIP{Trusted: mapped, Header: "X-Forwarded-For"}
	cases := []struct {
		name   string
		c      ClientIP
		remote string
		header http.Header
		want   string // "" means rejected
	}{
		{"untrusted peer", cf, "192.0.2.1:1", nil, "192.0.2.1"},
		{"untrusted peer, forged CF", cf, "192.0.2.1:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.5"}}, "192.0.2.1"},
		{"untrusted peer, forged XFF", xff, "192.0.2.1:1", http.Header{"X-Forwarded-For": {"203.0.113.5"}}, "192.0.2.1"},
		{"no proxies configured", none, "127.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.5"}}, "127.0.0.1"},
		{"trusted peer uses CF", cf, "127.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.5"}}, "203.0.113.5"},
		{"trusted v6 peer uses CF", cf, "[::1]:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.5"}}, "203.0.113.5"},
		{"trusted mapped peer", cf, "[::ffff:127.0.0.1]:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.5"}}, "203.0.113.5"},
		{"CF ignores XFF", cf, "127.0.0.1:1", http.Header{"X-Forwarded-For": {"203.0.113.5"}}, ""},
		{"CF missing", cf, "127.0.0.1:1", nil, ""},
		{"CF empty", cf, "127.0.0.1:1", http.Header{"Cf-Connecting-Ip": {""}}, ""},
		{"CF invalid", cf, "127.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"bakeries.example"}}, ""},
		{"CF list", cf, "127.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.5, 203.0.113.6"}}, ""},
		{"CF twice", cf, "127.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.5", "203.0.113.5"}}, ""},
		{"CF with port", cf, "127.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.5:80"}}, ""},
		{"CF leading zero", cf, "127.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.05"}}, ""},
		{"CF zone", cf, "127.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"fe80::1%eth0"}}, ""},
		{"CF bracketed v6", cf, "127.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"[2001:db8::1]"}}, ""},
		{"CF v6 by /64", cf, "127.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"2001:db8:1:2:aaaa::1"}}, "2001:db8:1:2::/64"},
		{"CF mapped v4", cf, "127.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"::ffff:203.0.113.5"}}, "203.0.113.5"},
		{"XFF single", xff, "127.0.0.1:1", http.Header{"X-Forwarded-For": {"203.0.113.5"}}, "203.0.113.5"},
		{"XFF rightmost untrusted", xff, "127.0.0.1:1", http.Header{"X-Forwarded-For": {"198.51.100.1, 203.0.113.5"}}, "203.0.113.5"},
		{"XFF skips trusted hops", xff, "127.0.0.1:1", http.Header{"X-Forwarded-For": {"198.51.100.1, 203.0.113.5, 10.1.2.3,127.0.0.1"}}, "203.0.113.5"},
		{"XFF joins values", xff, "127.0.0.1:1", http.Header{"X-Forwarded-For": {"198.51.100.1, 203.0.113.5", "10.1.2.3"}}, "203.0.113.5"},
		{"XFF all trusted", xff, "127.0.0.1:1", http.Header{"X-Forwarded-For": {"10.1.2.3, 127.0.0.1"}}, ""},
		{"XFF missing", xff, "127.0.0.1:1", nil, ""},
		{"XFF empty", xff, "127.0.0.1:1", http.Header{"X-Forwarded-For": {""}}, ""},
		{"XFF invalid first other", xff, "127.0.0.1:1", http.Header{"X-Forwarded-For": {"203.0.113.5, unknown, 10.0.0.1"}}, ""},
		{"XFF empty entry", xff, "127.0.0.1:1", http.Header{"X-Forwarded-For": {"203.0.113.5,,10.0.0.1"}}, ""},
		{"XFF invalid behind client", xff, "127.0.0.1:1", http.Header{"X-Forwarded-For": {"garbage, 203.0.113.5"}}, "203.0.113.5"},
		{"XFF v6 by /64", xff, "127.0.0.1:1", http.Header{"X-Forwarded-For": {"2001:db8:1:2::99"}}, "2001:db8:1:2::/64"},
		{"peer v6 by /64", cf, "[2001:db8:5:6:7::1]:1", nil, "2001:db8:5:6::/64"},
		{"bad remote addr", cf, "not-an-addr", nil, ""},
		{"mapped prefix, v4 peer", mappedCF, "127.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.5"}}, "203.0.113.5"},
		{"mapped prefix, mapped peer", mappedCF, "[::ffff:127.0.0.1]:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.5"}}, "203.0.113.5"},
		{"mapped prefix, peer outside", mappedCF, "127.0.0.2:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.5"}}, "127.0.0.2"},
		{"mapped /104 prefix, v4 peer", mappedCF, "10.9.8.7:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.5"}}, "203.0.113.5"},
		{"mapped prefix, XFF skips hops", mappedXFF, "127.0.0.1:1", http.Header{"X-Forwarded-For": {"203.0.113.5, 10.1.2.3, ::ffff:127.0.0.1, 127.0.0.1"}}, "203.0.113.5"},
		{"mapped prefix, XFF all trusted", mappedXFF, "127.0.0.1:1", http.Header{"X-Forwarded-For": {"10.1.2.3, 127.0.0.1"}}, ""},
		{"mapped prefix, XFF hop outside", mappedXFF, "127.0.0.1:1", http.Header{"X-Forwarded-For": {"203.0.113.5, 127.0.0.2"}}, "127.0.0.2"},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, "/t/bakeries", nil)
		r.RemoteAddr = c.remote
		for k, v := range c.header {
			r.Header[k] = v
		}
		got, ok := c.c.Key(r)
		if ok != (c.want != "") || got != c.want {
			t.Errorf("%s: Key = %q %v, want %q", c.name, got, ok, c.want)
		}
	}
}
