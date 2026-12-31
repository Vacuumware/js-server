package safetext

import (
	"encoding/json"
	"strings"
	"testing"
)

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

func TestAppendJSON(t *testing.T) {
	cases := map[string]string{
		"":                `""`,
		"Bäckerei 🥐":      `"Bäckerei 🥐"`,
		`q"b\s/<&>`:       `"q\"b\\s/<&>"`,
		"esc\x1b[2J\x7f":  `"esc\u001b[2J\u007f"`,
		"\u009b\u0085":    `"\u009b\u0085"`,
		"a\u2028b\u2029c": `"a\u2028b\u2029c"`,
		"rtl\u202e\ufeff": `"rtl\u202e\ufeff"`,
		"tag\U000E0001":   `"tag\udb40\udc01"`,
		"\t\n\r\x00":      `"\u0009\u000a\u000d\u0000"`,
		"bad\xffbyte":     `"bad\ufffdbyte"`,
	}
	for in, want := range cases {
		got := AppendJSON([]byte("x"), in)
		if string(got) != "x"+want {
			t.Errorf("AppendJSON(%q) = %s, want %s", in, got[1:], want)
			continue
		}
		var back string
		if err := json.Unmarshal(got[1:], &back); err != nil {
			t.Errorf("AppendJSON(%q) is not valid JSON: %v", in, err)
		} else if want := strings.ToValidUTF8(in, "\ufffd"); back != want {
			t.Errorf("AppendJSON(%q) decodes to %q, want %q", in, back, want)
		}
	}
}

func TestAppendJSONLeavesNoRawUnsafeRunes(t *testing.T) {
	var all []rune
	for r := rune(0); r <= 0x2fff; r++ {
		all = append(all, r)
	}
	all = append(all, 0xe0001, 0xe007f, 0x1f950)
	in := string(all)
	out := AppendJSON(nil, in)
	for _, r := range string(out) {
		if NeedsEscape(r) {
			t.Fatalf("raw U+%04X in output", r)
		}
	}
	var back string
	if err := json.Unmarshal(out, &back); err != nil || back != in {
		t.Errorf("round trip failed: %v", err)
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
