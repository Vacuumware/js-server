// Package safetext implements the one escaping rule for untrusted text
// written to a terminal or an export (spec §2).
package safetext

import (
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// NeedsEscape reports whether r must be written as a \uXXXX escape: C0 and C1
// controls, DEL, U+2028, U+2029, and every format (Cf) character such as
// bidi controls.
func NeedsEscape(r rune) bool {
	return r < 0x20 || (r >= 0x7f && r <= 0x9f) || r == 0x2028 || r == 0x2029 || unicode.Is(unicode.Cf, r)
}

// Escape returns s with every character covered by NeedsEscape written as
// \uXXXX (lowercase hex, UTF-16 surrogate pairs above U+FFFF). Invalid UTF-8
// bytes are written as \ufffd so no raw byte of them reaches the output.
func Escape(s string) string {
	return string(appendSafe(nil, s, false))
}

// AppendJSON appends s to dst as a JSON string literal under the same rule as
// Escape, additionally escaping '"' and '\'. The \uXXXX escapes are standard
// JSON escapes, so the literal decodes back to s (with invalid UTF-8 bytes as
// U+FFFD, as any JSON decoder reads them).
func AppendJSON(dst []byte, s string) []byte {
	dst = append(dst, '"')
	dst = appendSafe(dst, s, true)
	return append(dst, '"')
}

func appendSafe(dst []byte, s string, quote bool) []byte {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case r == utf8.RuneError && size <= 1:
			dst = appendEscape(dst, utf8.RuneError)
		case quote && (r == '"' || r == '\\'):
			dst = append(dst, '\\', byte(r))
		case NeedsEscape(r):
			if r > 0xffff {
				hi, lo := utf16.EncodeRune(r)
				dst = appendEscape(dst, hi)
				dst = appendEscape(dst, lo)
			} else {
				dst = appendEscape(dst, r)
			}
		default:
			dst = utf8.AppendRune(dst, r)
		}
	}
	return dst
}

func appendEscape(dst []byte, r rune) []byte {
	const hex = "0123456789abcdef"
	return append(dst, '\\', 'u', hex[r>>12&0xf], hex[r>>8&0xf], hex[r>>4&0xf], hex[r&0xf])
}
