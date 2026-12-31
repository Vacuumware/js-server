// Package antispam holds the stateless timing token, the bounded rate
// limiters, and client IP derivation for the public listener (spec §7).
package antispam

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	// TokenMinAge and TokenMaxAge bound the age of an accepted token.
	TokenMinAge = 2 * time.Second
	TokenMaxAge = 2 * time.Hour
	// KeySize is the HMAC key length in bytes.
	KeySize   = 32
	nonceSize = 16
	macSize   = sha256.Size
)

var b64 = base64.RawURLEncoding.Strict()

// NewKey returns a fresh random HMAC key. It lives in memory only.
func NewKey() ([]byte, error) {
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

// Token is a parsed, verified timing token.
type Token struct {
	Nonce  string
	Issued time.Time
}

// Expires returns the first instant at which the token is no longer valid.
// VerifyToken accepts an age of exactly TokenMaxAge, so this lies just after
// it; per-token counters must live until then.
func (t Token) Expires() time.Time {
	return t.Issued.Add(TokenMaxAge + time.Nanosecond)
}

// IssueToken returns "v1.<issued_unix_ms>.<nonce>.<mac>" bound to site and
// origin.
func IssueToken(key []byte, site, origin string, now time.Time) (string, error) {
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	issued := strconv.FormatInt(now.UnixMilli(), 10)
	n := b64.EncodeToString(nonce)
	return "v1." + issued + "." + n + "." + b64.EncodeToString(tokenMAC(key, site, origin, issued, n)), nil
}

var (
	ErrTokenFormat = errors.New("token malformed")
	ErrTokenMAC    = errors.New("token mac mismatch")
	ErrTokenAge    = errors.New("token too young or expired")
)

// VerifyToken checks a token against the request's site and exact origin and
// its age against now. Any parse error fails.
func VerifyToken(key []byte, token, site, origin string, now time.Time) (Token, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 4 || parts[0] != "v1" {
		return Token{}, ErrTokenFormat
	}
	issued, nonce, mac := parts[1], parts[2], parts[3]
	ms, ok := parseMillis(issued)
	if !ok {
		return Token{}, ErrTokenFormat
	}
	if _, ok := decodeCanonical(nonce, nonceSize); !ok {
		return Token{}, ErrTokenFormat
	}
	got, ok := decodeCanonical(mac, macSize)
	if !ok {
		return Token{}, ErrTokenFormat
	}
	if !hmac.Equal(got, tokenMAC(key, site, origin, issued, nonce)) {
		return Token{}, ErrTokenMAC
	}
	tok := Token{Nonce: nonce, Issued: time.UnixMilli(ms)}
	if now.Sub(tok.Issued) < TokenMinAge || !now.Before(tok.Expires()) {
		return Token{}, ErrTokenAge
	}
	return tok, nil
}

// decodeCanonical decodes unpadded base64url of exactly size bytes. The
// strict decoder still skips CR and LF, so the input must also equal the
// re-encoding of its bytes.
func decodeCanonical(s string, size int) ([]byte, bool) {
	raw, err := b64.DecodeString(s)
	if err != nil || len(raw) != size || b64.EncodeToString(raw) != s {
		return nil, false
	}
	return raw, true
}

func tokenMAC(key []byte, site, origin, issued, nonce string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("v1|" + site + "|" + origin + "|" + issued + "|" + nonce))
	return m.Sum(nil)
}

// parseMillis parses a non-negative decimal int64 without sign or leading
// zeros, the form IssueToken writes.
func parseMillis(s string) (int64, bool) {
	if s == "" || len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}
