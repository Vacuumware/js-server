// Package safetext implements the one escaping rule for untrusted text
// written to a terminal or an export (spec §2).
package safetext

import (
	"strings"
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
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case r == utf8.RuneError && size <= 1:
			writeEscape(&b, utf8.RuneError)
		case NeedsEscape(r):
			if r > 0xffff {
				hi, lo := utf16.EncodeRune(r)
				writeEscape(&b, hi)
				writeEscape(&b, lo)
			} else {
				writeEscape(&b, r)
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func writeEscape(b *strings.Builder, r rune) {
	const hex = "0123456789abcdef"
	b.WriteString(`\u`)
	b.WriteByte(hex[r>>12&0xf])
	b.WriteByte(hex[r>>8&0xf])
	b.WriteByte(hex[r>>4&0xf])
	b.WriteByte(hex[r&0xf])
}
