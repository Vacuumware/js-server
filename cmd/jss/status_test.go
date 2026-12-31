package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Vacuumware/js-server/internal/store"
)

func TestStatusUsageErrors(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "js-server.db")
	for _, args := range [][]string{
		{"status", "extra", "--db", db},
		{"status", "bakeries", "--db", db},
		{"status", "--db"},
		{"status", "--db="},
		{"status", "--db", ""},
		{"status", "--db", "bäckerei.db"},
		{"status", "--db", "a\x1bb.db"},
		{"status", "--db", "a\tb.db"},
		{"status", "--db", "a\x7fb.db"},
		{"status", "--db", db, "--db", db},
		{"status", "--db=" + db, "--db", db},
		{"status", "-db", db},
		{"status", "--DB", db},
		{"status", "--after-id", "1", "--db", db},
		{"status", "--bogus", "--db", db},
		{"status", "--", "--db", db},
		{"status", "-h", "extra", "--db", db},
		{"status", "-h", "--db="},
		{"status", "--help", "--help", "--db", db},
		{"status", "--help=1", "--db", db},
		{"status", "-h=1", "--db", db},
		{"STATUS", "--db", db},
		{"Status", "--db", db},
		{"statuses", "--db", db},
		{"status\u202e", "--db", db},
	} {
		r := runJSS(t, args...)
		if r.code != exitUsage || r.stdout != "" {
			t.Errorf("jss %q = %d stdout %q, want 2", args, r.code, r.stdout)
		}
		if lines := strings.Count(r.stderr, "\n"); !strings.HasPrefix(r.stderr, "jss: ") || lines < 2 || !strings.Contains(r.stderr, "usage:") {
			t.Errorf("jss %q stderr = %q, want one-line error and short usage", args, r.stderr)
		}
		for _, raw := range []string{"\x1b", "\u202e"} {
			if strings.Contains(r.stderr, raw) {
				t.Errorf("jss %q stderr contains raw %q", args, raw)
			}
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("usage errors touched the directory: %v", entries)
	}
}

func TestStatusHelpAndDatabaseChecks(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "js-server.db")
	for _, args := range [][]string{{"status", "-h"}, {"status", "--help", "--db", db}, {"status", "--db=" + db, "-h"}} {
		r := runJSS(t, args...)
		if r.code != exitOK || !strings.Contains(r.stdout, "Usage:\n  jss status [--db <path>]") || r.stderr != "" {
			t.Errorf("jss %q = %d %q %q", args, r.code, r.stdout, r.stderr)
		}
	}
	if r := runJSS(t, "status", "--db", db); r.code != exitRuntime || !strings.Contains(r.stderr, "run `jss up` first") {
		t.Errorf("missing database = %d %q", r.code, r.stderr)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("status created files: %v", entries)
	}
	db = newDB(t)
	if err := os.Chmod(db, 0o644); err != nil {
		t.Fatal(err)
	}
	if r := runJSS(t, "status", "--db", db); r.code != exitRuntime {
		t.Errorf("status on 0644 = %d, want 1", r.code)
	}
}

func TestStatusSafeText(t *testing.T) {
	db := newDB(t)
	if r := runJSS(t, "site", "add", "bakeries", "--db", db); r.code != exitOK {
		t.Fatal(r.stderr)
	}
	rawExec(t, db, "INSERT INTO site_origins (site, origin) VALUES ('bakeries', ?)", "https://x\x1b[2J\u009b\x7f\u2028\u202e.example")
	data := "{\"k\u202e\\u001b\\u009b\\u007f\u2028\":\"v\\u001b\\u009b\\u007f\u2028\u202e\"," +
		"\"nested\":{\"in\\u001b\u202e\":[\"x\\u009b\\u007f\u2028\u202e\"]}}"
	rawExec(t, db, "INSERT INTO submissions (site, module, origin, received_at, data) VALUES ('bakeries', 'popover', ?, '2026-12-30T08:51:03.123Z', ?)",
		"https://o\x1b.example", data)
	r := runJSS(t, "status", "--db", db)
	if r.code != exitOK {
		t.Fatal(r.stderr)
	}
	for _, want := range []string{
		`https://x\u001b[2J\u009b\u007f\u2028\u202e.example`,
		`k\u202e\u001b\u009b\u007f\u2028: v\u001b\u009b\u007f\u2028\u202e`,
		`nested: {"in\u001b\u202e":["x\u009b\u007f\u2028\u202e"]}`,
		`https://o\u001b.example`,
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("status lacks %s\n%s", want, r.stdout)
		}
	}
	for _, raw := range []string{"\x1b", "\u009b", "\x7f", "\u2028", "\u202e"} {
		if strings.Contains(r.stdout, raw) {
			t.Errorf("status output contains raw %q", raw)
		}
	}
}

// TestStatusTimeZone runs `jss status` as a separate process with TZ set:
// times show in that zone while storage and export stay UTC.
func TestStatusTimeZone(t *testing.T) {
	db := newDB(t)
	if r := runJSS(t, "site", "add", "bakeries", "--origin", "https://bakeries.example", "--db", db); r.code != exitOK {
		t.Fatal(r.stderr)
	}
	rawExec(t, db, "INSERT INTO submissions (site, module, origin, received_at, data) VALUES ('bakeries', 'popover', 'https://bakeries.example', '2026-12-30T08:51:03.123Z', '{}')")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "status", "--db", db)
	cmd.Env = append(os.Environ(), "JSS_TEST_AS_MAIN=1", "TZ=Africa/Johannesburg")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v: %s", err, errb.String())
	}
	if !strings.Contains(out.String(), "#1  30 Dec 2026, 10:51 SAST  bakeries  popover  https://bakeries.example") {
		t.Errorf("status in SAST:\n%s", out.String())
	}
	if r := runJSS(t, "export", "--db", db); !strings.Contains(r.stdout, `"received_at":"2026-12-30T08:51:03.123Z"`) {
		t.Errorf("export = %q, want UTC", r.stdout)
	}
}

// TestStatusPageFromUp checks the page served by a running `jss up`: the
// 50 newest of 51 submissions, the embed tag, and the vendored stylesheet,
// while the public listener answers 404 for both routes.
func TestStatusPageFromUp(t *testing.T) {
	db := filepath.Join(t.TempDir(), "js-server.db")
	mods := t.TempDir()
	if err := os.WriteFile(filepath.Join(mods, "popover.js"), []byte("/* popover */"), 0o600); err != nil {
		t.Fatal(err)
	}
	publicAddr, statusAddr, _, _ := startUpFull(t, db, mods, "--public-url", "https://js.example.com")
	if r := runJSS(t, "site", "add", "bakeries", "--origin", "https://bakeries.example", "--db", db); r.code != exitOK {
		t.Fatal(r.stderr)
	}
	if r := runJSS(t, "module", "enable", "bakeries", "popover", "--db", db); r.code != exitOK {
		t.Fatal(r.stderr)
	}
	st, err := store.Open(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 51; i++ {
		data := fmt.Sprintf(`{"message":"note %d <script>alert(1)</script>","path":""}`, i)
		if err := st.InsertSubmission(context.Background(), "bakeries", "popover", "https://bakeries.example", []byte(data), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()

	var body string
	eventually(t, "site served", func() bool {
		var resp *http.Response
		resp, body = get(t, "GET", "http://"+statusAddr+"/", "")
		return resp.StatusCode == 200 && resp.Header.Get("Content-Type") == "text/html; charset=utf-8" &&
			strings.Contains(body, "bytes · ")
	})
	for _, want := range []string{
		"50 newest of 51 across all sites.",
		"<div><dt>message</dt><dd>note 51 &lt;script&gt;alert(1)&lt;/script&gt;</dd></div>",
		`<div><dt>path</dt><dd><span class="muted">—</span></dd></div>`,
		`&lt;script src=&#34;https:/<wbr>/<wbr>js.example.com/<wbr>s/<wbr>bakeries.js&#34; defer&gt;`,
		`<code>popover</code><span class="sb-badge sb-badge--info">On</span>`,
		`<tr><td>bakeries</td><td class="sb-cell--num sb-cell--mono">51</td><td class="sb-cell--num sb-cell--mono">51</td></tr>`,
		`<span class="jss-sr">running</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	if strings.Contains(body, ">#1<") || strings.Count(body, "<article") != 50 || strings.Contains(body, "<script>") {
		t.Error("page shows more than the 50 newest or unescaped data")
	}
	resp, css := get(t, "GET", "http://"+statusAddr+"/style.css", "")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/css; charset=utf-8" || !strings.Contains(css, "MIT License") {
		t.Errorf("/style.css = %d %v", resp.StatusCode, resp.Header)
	}
	for _, p := range []string{"/", "/style.css"} {
		if resp, body := get(t, "GET", "http://"+publicAddr+p, ""); resp.StatusCode != 404 || body != `{"error":"not_found"}` {
			t.Errorf("public %s = %d %q", p, resp.StatusCode, body)
		}
	}
}
