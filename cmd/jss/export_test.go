package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Vacuumware/js-server/internal/safetext"
)

func TestExportUsageErrors(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "js-server.db")
	for _, args := range [][]string{
		{"export", "extra", "--db", db},
		{"export", "--after-id", "", "--db", db},
		{"export", "--after-id=", "--db", db},
		{"export", "--after-id", "-1", "--db", db},
		{"export", "--after-id", "+1", "--db", db},
		{"export", "--after-id", "-0", "--db", db},
		{"export", "--after-id", "01", "--db", db},
		{"export", "--after-id", "00", "--db", db},
		{"export", "--after-id", "1.0", "--db", db},
		{"export", "--after-id", "1e3", "--db", db},
		{"export", "--after-id", "0x1", "--db", db},
		{"export", "--after-id", " 1", "--db", db},
		{"export", "--after-id", "1 ", "--db", db},
		{"export", "--after-id", "1\n", "--db", db},
		{"export", "--after-id", "9223372036854775808", "--db", db},
		{"export", "--after-id", "99999999999999999999", "--db", db},
		{"export", "--after-id", "１", "--db", db},
		{"export", "--after-id", "\u202e1", "--db", db},
		{"export", "--after-id", "abc", "--db", db},
		{"export", "--after-id", "1", "--after-id", "2", "--db", db},
		{"export", "--after-id", "1", "--after-id=1", "--db", db},
		{"export", "--db", db, "--after-id"},
		{"export", "-after-id", "1", "--db", db},
		{"export", "--after_id", "1", "--db", db},
		{"export", "--bogus", "--db", db},
		{"export", "--db="},
		{"export", "--db", ""},
		{"export", "--db", "bäckerei.db"},
		{"export", "--db", "a\x1bb.db"},
		{"export", "--db", db, "--db", db},
		{"export", "-h", "--after-id", "-1", "--db", db},
		{"export", "--help", "extra", "--db", db},
		{"export", "--help", "--help", "--db", db},
		{"export", "--help=1", "--db", db},
		{"export", "-h", "--db="},
		{"EXPORT", "--db", db},
		{"exports", "--db", db},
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

// TestCLIErrorSafeText checks that untrusted text echoed in a CLI error reaches
// the safe-text rule unchanged, so it shows the exact \uXXXX escapes.
func TestCLIErrorSafeText(t *testing.T) {
	db := filepath.Join(t.TempDir(), "js-server.db")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"export", "--a\x1bb", "--db", db}, `jss: unknown flag "--a\u001bb"`},
		{[]string{"export", "--a\nb", "--db", db}, `jss: unknown flag "--a\u000ab"`},
		{[]string{"export", "--a\x7fb\u009b", "--db", db}, `jss: unknown flag "--a\u007fb\u009b"`},
		{[]string{"export", "--a\u2028b\u2029", "--db", db}, `jss: unknown flag "--a\u2028b\u2029"`},
		{[]string{"export", "-\u202ex", "--db", db}, `jss: unknown flag "-\u202ex"`},
		{[]string{"export", "--a\U000e0001", "--db", db}, `jss: unknown flag "--a\udb40\udc01"`},
		{[]string{"export", "--bäckerei", "--db", db}, `jss: unknown flag "--bäckerei"`},
		{[]string{"export", "--a\"b\\c", "--db", db}, `jss: unknown flag "--a"b\c"`},
		{[]string{"exp\x1bort"}, `jss: unknown command "exp\u001bort"`},
		{[]string{"site", "a\x1bb"}, `jss: site: unknown subcommand "a\u001bb"`},
		{[]string{"module", "a\u202eb"}, `jss: module: unknown subcommand "a\u202eb"`},
	} {
		r := runJSS(t, tc.args...)
		first, _, _ := strings.Cut(r.stderr, "\n")
		if r.code != exitUsage || first != tc.want {
			t.Errorf("jss %q = %d, first stderr line %q, want %q", tc.args, r.code, first, tc.want)
		}
	}
}

func TestExportHelp(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"export", "-h"},
		{"export", "--help"},
		{"export", "--after-id", "5", "-h", "--db", filepath.Join(dir, "x.db")},
	} {
		r := runJSS(t, args...)
		if r.code != exitOK || !strings.Contains(r.stdout, "jss export [--after-id <n>]") || r.stderr != "" {
			t.Errorf("jss %v = %d %q %q", args, r.code, r.stdout, r.stderr)
		}
	}
	if r := runJSS(t, "-h"); !strings.Contains(r.stdout, "export [--after-id <n>]") {
		t.Error("top-level help does not list export")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("help touched the directory: %v", entries)
	}
}

func TestExportDatabaseChecks(t *testing.T) {
	dir := t.TempDir()
	r := runJSS(t, "export", "--db", filepath.Join(dir, "js-server.db"))
	if r.code != exitRuntime || !strings.Contains(r.stderr, "run `jss up` first") || r.stdout != "" {
		t.Errorf("missing database = %d %q", r.code, r.stderr)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("export created files: %v", entries)
	}
	db := newDB(t)
	if err := os.Chmod(db, 0o644); err != nil {
		t.Fatal(err)
	}
	if r := runJSS(t, "export", "--db", db); r.code != exitRuntime {
		t.Errorf("0644 database = %d, want 1", r.code)
	}
}

func TestExportEmptyAndBadData(t *testing.T) {
	db := newDB(t)
	if r := runJSS(t, "export", "--db", db); r.code != exitOK || r.stdout != "" || r.stderr != "" {
		t.Errorf("empty export = %d %q %q", r.code, r.stdout, r.stderr)
	}
	insert := "INSERT INTO submissions (id, site, module, origin, received_at, data) VALUES (?, 'bakeries', 'popover', 'https://bakeries.example', '2026-12-30T08:51:03.123Z', ?)"
	rawExec(t, db, insert, 1, `{"ok":true}`)
	rawExec(t, db, insert, 2, "not json \x1b[2J\u202e")
	r := runJSS(t, "export", "--db", db)
	if r.code != exitRuntime || !strings.Contains(r.stderr, "submission 2") || strings.ContainsAny(r.stderr, "\x1b\u202e") {
		t.Errorf("bad stored data = %d stderr %q", r.code, r.stderr)
	}
	if r := runJSS(t, "export", "--after-id", "2", "--db", db); r.code != exitOK || r.stdout != "" {
		t.Errorf("after the bad row = %d %q %q", r.code, r.stdout, r.stderr)
	}
}

// TestExportCLIAndHTTPMatch checks spec §12 "Submissions and export": both
// exports give identical bytes in ascending id order, honour after_id, carry
// no IP fields, and write every unsafe character as an escape that decodes
// back to the original.
func TestExportCLIAndHTTPMatch(t *testing.T) {
	db := newDB(t)
	const evil = "\x1b[2J\u009b\x7f\u2028\u2029\u202e"
	evilData := map[string]any{"msg" + evil: "v" + evil,
		"nested": map[string]any{"k" + evil: []any{"a" + evil, map[string]any{"d" + evil: "x" + evil}}}}
	evilJSON, err := json.Marshal(evilData)
	if err != nil {
		t.Fatal(err)
	}
	stored := []string{`{"message":"hello","path":"/"}`, string(evilJSON), `{"n":1.5,"b":false,"z":null}`}
	insert := "INSERT INTO submissions (id, site, module, origin, received_at, data) VALUES (?, ?, 'popover', ?, ?, ?)"
	for i, id := range []int{7, 2, 4} {
		site := []string{"bakeries", "florists", "printshops"}[i]
		rawExec(t, db, insert, id, site, "https://"+site+".example", "2026-12-30T08:51:0"+string(rune('0'+i))+".123Z", stored[i])
	}

	publicAddr, statusAddr, _, _ := startUpDB(t, db)
	for _, p := range []string{"/export.jsonl", "/export.jsonl?after_id=1"} {
		if resp, body := get(t, "GET", "http://"+publicAddr+p, ""); resp.StatusCode != 404 || body != `{"error":"not_found"}` {
			t.Errorf("public %s = %d %q", p, resp.StatusCode, body)
		}
	}
	for _, c := range []struct {
		after   string
		wantIDs []float64
	}{
		{"", []float64{2, 4, 7}},
		{"0", []float64{2, 4, 7}},
		{"2", []float64{4, 7}},
		{"6", []float64{7}},
		{"7", nil},
		{"9223372036854775807", nil},
	} {
		cliArgs, query := []string{"export", "--db", db}, ""
		if c.after != "" {
			cliArgs = append(cliArgs, "--after-id", c.after)
			query = "?after_id=" + c.after
		}
		cli := runJSS(t, cliArgs...)
		resp, body := get(t, "GET", "http://"+statusAddr+"/export.jsonl"+query, "")
		if cli.code != exitOK || cli.stderr != "" || resp.StatusCode != 200 {
			t.Fatalf("after %q: cli %d %q, http %d", c.after, cli.code, cli.stderr, resp.StatusCode)
		}
		if body != cli.stdout {
			t.Errorf("after %q: HTTP and CLI differ:\nhttp %q\ncli  %q", c.after, body, cli.stdout)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/jsonl; charset=utf-8" {
			t.Errorf("Content-Type = %q", ct)
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Cross-Origin-Resource-Policy") != "same-origin" ||
			resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("export headers = %v", resp.Header)
		}
		var ids []float64
		for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
			if line == "" {
				continue
			}
			var obj map[string]any
			if err := json.Unmarshal([]byte(line), &obj); err != nil {
				t.Fatalf("invalid JSON line %q: %v", line, err)
			}
			keys := make([]string, 0, len(obj))
			for k := range obj {
				keys = append(keys, k)
			}
			if len(obj) != 6 || obj["id"] == nil || obj["site"] == nil || obj["module"] == nil ||
				obj["origin"] == nil || obj["received_at"] == nil || obj["data"] == nil {
				t.Errorf("line keys = %v", keys)
			}
			ids = append(ids, obj["id"].(float64))
		}
		if !reflect.DeepEqual(ids, c.wantIDs) {
			t.Errorf("after %q: ids = %v, want %v", c.after, ids, c.wantIDs)
		}
	}

	_, body := get(t, "GET", "http://"+statusAddr+"/export.jsonl", "")
	lines := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	for _, line := range lines {
		for _, r := range line {
			if safetext.NeedsEscape(r) {
				t.Errorf("raw U+%04X in export line %q", r, line)
			}
		}
	}
	for _, esc := range []string{`\u001b`, `\u009b`, `\u007f`, `\u2028`, `\u2029`, `\u202e`} {
		if !strings.Contains(lines[0], esc) {
			t.Errorf("export lacks %s", esc)
		}
	}
	var evilLine struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &evilLine); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(evilLine.Data, evilData) {
		t.Errorf("data does not decode back:\n%#v\nwant\n%#v", evilLine.Data, evilData)
	}
	if want := stored[2]; !strings.HasSuffix(lines[1], `"data":`+want+`}`) {
		t.Errorf("key order or values changed: %s", lines[1])
	}

	if resp, body := get(t, "GET", "http://"+statusAddr+"/export.jsonl?after_id=-1", ""); resp.StatusCode != 400 || body != "bad request\n" {
		t.Errorf("bad after_id = %d %q", resp.StatusCode, body)
	}
}
