package safetext

import "testing"

func TestEscape(t *testing.T) {
	cases := map[string]string{
		"":                      "",
		"bakery":                "bakery",
		"Bäckerei ☕ 🥐":          "Bäckerei ☕ 🥐",
		"tab\there":             `tab\u0009here`,
		"line\nbreak\r":         `line\u000abreak\u000d`,
		"\x00":                  `\u0000`,
		"esc\x1b[31m":           `esc\u001b[31m`,
		"del\x7f":               `del\u007f`,
		"csi\u009b":             `csi\u009b`,
		"\u0085":                `\u0085`,
		"a\u2028b\u2029c":       `a\u2028b\u2029c`,
		"rtl\u202eevil":         `rtl\u202eevil`,
		"zw\u200bj\u200d\ufeff": `zw\u200bj\u200d\ufeff`,
		"tag\U000E0001":         `tag\udb40\udc01`,
		"bad\xffbyte\x9b":       `bad\ufffdbyte\ufffd`,
		`back\slash "q"`:        `back\slash "q"`,
	}
	for in, want := range cases {
		if got := Escape(in); got != want {
			t.Errorf("Escape(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEscapeLeavesNoRawUnsafeRunes(t *testing.T) {
	var all []rune
	for r := rune(0); r <= 0x2fff; r++ {
		all = append(all, r)
	}
	for _, r := range Escape(string(all)) {
		if NeedsEscape(r) {
			t.Fatalf("raw U+%04X in output", r)
		}
	}
}
