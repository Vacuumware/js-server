package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Vacuumware/js-server/internal/store"
)

func TestModuleUsageErrors(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "js-server.db")
	for _, args := range [][]string{
		{"module"},
		{"module", "toggle", "bakeries", "popover"},
		{"module", "enable"},
		{"module", "enable", "bakeries"},
		{"module", "enable", "bakeries", "popover", "banner"},
		{"module", "enable", "Bakeries", "popover"},
		{"module", "enable", "bakeries", "Popover"},
		{"module", "enable", "bakeries", "popover.js"},
		{"module", "enable", "bakeries", "../popover"},
		{"module", "enable", "bakeries", "pop over"},
		{"module", "enable", "bakeries", ""},
		{"module", "enable", "", "popover"},
		{"module", "enable", "bäckerei", "popover"},
		{"module", "enable", "bakeries", "popover\x1b"},
		{"module", "enable", "bakeries", strings.Repeat("p", 33)},
		{"module", "enable", "bakeries", "-popover"},
		{"module", "disable", "bakeries"},
		{"module", "disable", "bakeries", "Popover"},
		{"module", "disable", "bakeries", "popover", "--bogus"},
		{"module", "enable", "bakeries", "popover", "--db="},
		{"module", "enable", "Bakeries", "popover", "-h"},
		{"module", "-h", "enable"},
		{"reload", "extra"},
		{"reload", "--bogus"},
		{"reload", "--db="},
		{"reload", "--db", "a.db", "--db", "b.db"},
		{"reload", "-h", "extra"},
		{"reload", "--help", "--help"},
	} {
		full := args
		if !strings.HasPrefix(args[len(args)-1], "--db") && !strings.Contains(strings.Join(args, " "), "--db ") {
			full = append(append([]string{}, args...), "--db", db)
		}
		r := runJSS(t, full...)
		if r.code != exitUsage || !strings.HasPrefix(r.stderr, "jss: ") || !strings.Contains(r.stderr, "usage:") {
			t.Errorf("jss %q = %d %q, want 2 with usage", full, r.code, r.stderr)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("usage errors touched the directory: %v", entries)
	}
}

func TestModuleRuntimeErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "js-server.db")
	for _, args := range [][]string{{"module", "enable", "bakeries", "popover"}, {"module", "disable", "bakeries", "popover"}, {"reload"}} {
		r := runJSS(t, append(args, "--db", missing)...)
		if r.code != exitRuntime || !strings.Contains(r.stderr, "run `jss up` first") {
			t.Errorf("%v on missing db = %d %q", args, r.code, r.stderr)
		}
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Error("a non-up command created the database")
	}

	db := newDB(t)
	runJSS(t, "site", "add", "bakeries", "--db", db)
	rawExec(t, db, "INSERT INTO module_files (file, status, bytes, sha256) VALUES ('popover.js', 'loaded', 1, 'x'), ('banner.js', 'not_utf8', 0, '')")
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"module", "enable", "bakeries", "survey"}, exitRuntime},
		{[]string{"module", "enable", "bakeries", "banner"}, exitRuntime},
		{[]string{"module", "enable", "florists", "popover"}, exitRuntime},
		{[]string{"module", "disable", "florists", "popover"}, exitRuntime},
		{[]string{"module", "enable", "bakeries", "popover"}, exitOK},
		{[]string{"module", "enable", "bakeries", "popover"}, exitOK},
		{[]string{"module", "disable", "bakeries", "survey"}, exitOK},
	} {
		if r := runJSS(t, append(c.args, "--db", db)...); r.code != c.code {
			t.Errorf("%v = %d %q, want %d", c.args, r.code, r.stderr, c.code)
		}
	}
	if r := runJSS(t, "site", "list", "--db", db); r.stdout != "bakeries\t\tpopover\n" {
		t.Errorf("site list = %q", r.stdout)
	}
	if r := runJSS(t, "module", "disable", "bakeries", "popover", "--db", db); r.code != exitOK {
		t.Errorf("disable = %d", r.code)
	}
	if r := runJSS(t, "site", "list", "--db", db); r.stdout != "bakeries\t\t\n" {
		t.Errorf("site list after disable = %q", r.stdout)
	}
}

func TestReloadWithoutServer(t *testing.T) {
	db := newDB(t)
	start := time.Now()
	r := runJSS(t, "reload", "--db", db)
	if r.code != exitRuntime || !strings.Contains(r.stderr, "reload requested; is `jss up` running?") {
		t.Errorf("reload without server = %d %q", r.code, r.stderr)
	}
	if waited := time.Since(start); waited < reloadWait {
		t.Errorf("gave up after %v", waited)
	}
	st, err := store.Open(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if rs, _ := st.ReloadState(context.Background()); rs.Requested != 1 || rs.Done != 0 {
		t.Errorf("reload row = %+v, want the request kept", rs)
	}
	st.Close()

	// The recorded request runs at the next start.
	_, _, _, stop := startUpDB(t, db)
	stop()
	st, _ = store.Open(context.Background(), db)
	defer st.Close()
	if rs, _ := st.ReloadState(context.Background()); rs.Done != 1 || rs.LoadedAt == "" {
		t.Errorf("reload row after start = %+v", rs)
	}
}

// runChild runs the test binary as the real jss in a separate process.
func runChild(t *testing.T, args ...string) result {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(), "JSS_TEST_AS_MAIN=1")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return result{code, out.String(), errb.String()}
}

// eventually polls cond for up to 2 s, the spec's pickup allowance.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not picked up within 2 s: %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func fetch(t *testing.T, method, url string, header http.Header, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b bytes.Buffer
	b.ReadFrom(resp.Body)
	return resp, b.String()
}

func tokenStatus(t *testing.T, base, site, origin string) int {
	resp, _ := fetch(t, "GET", base+"/t/"+site, http.Header{"Origin": {origin}}, "")
	return resp.StatusCode
}

func TestTwoProcessPickup(t *testing.T) {
	db := filepath.Join(t.TempDir(), "js-server.db")
	mods := t.TempDir()
	popover := filepath.Join(mods, "popover.js")
	if err := os.WriteFile(popover, []byte("popover v1 // trailing"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mods, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	publicAddr, _, logs, _ := startUpFull(t, db, mods)
	base := "http://" + publicAddr
	const (
		bakeries    = "https://bakeries.example"
		bakeriesWWW = "https://www.bakeries.example"
	)

	if resp, body := fetch(t, "GET", base+"/s/bakeries.js", nil, ""); resp.StatusCode != 404 || body != "not found" {
		t.Fatalf("unknown site script = %d %q", resp.StatusCode, body)
	}
	if r := runChild(t, "site", "add", "bakeries", "--origin", bakeries, "--db", db); r.code != exitOK {
		t.Fatalf("site add = %d %q", r.code, r.stderr)
	}
	eventually(t, "site add", func() bool { return tokenStatus(t, base, "bakeries", bakeries) == 200 })
	resp, runtimeOnly := fetch(t, "GET", base+"/s/bakeries.js", nil, "")
	etag1 := resp.Header.Get("ETag")
	if resp.StatusCode != 200 || strings.Contains(runtimeOnly, "/* module:") || etag1 == "" {
		t.Fatalf("runtime-only script = %d %q", resp.StatusCode, etag1)
	}

	if r := runChild(t, "module", "enable", "bakeries", "notes", "--db", db); r.code != exitRuntime {
		t.Errorf("enable unloaded module = %d", r.code)
	}
	if r := runChild(t, "module", "enable", "bakeries", "popover", "--db", db); r.code != exitOK {
		t.Fatalf("module enable = %d %q", r.code, r.stderr)
	}
	var etag2 string
	eventually(t, "module enable", func() bool {
		resp, body := fetch(t, "GET", base+"/s/bakeries.js", nil, "")
		etag2 = resp.Header.Get("ETag")
		return etag2 != etag1 && strings.Contains(body, "/* module: popover */\n(function (jss) {\npopover v1 // trailing\n})(jss(\"popover\"));\n")
	})
	if resp, _ := fetch(t, "GET", base+"/s/bakeries.js", http.Header{"If-None-Match": {etag2}}, ""); resp.StatusCode != 304 {
		t.Errorf("If-None-Match = %d", resp.StatusCode)
	}

	if r := runChild(t, "site", "origins", "bakeries", bakeriesWWW, "--db", db); r.code != exitOK {
		t.Fatalf("site origins = %d %q", r.code, r.stderr)
	}
	eventually(t, "site origins", func() bool {
		return tokenStatus(t, base, "bakeries", bakeriesWWW) == 200 && tokenStatus(t, base, "bakeries", bakeries) == 403
	})

	if err := os.WriteFile(popover, []byte("popover v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runChild(t, "reload", "--db", db)
	sum := sha256.Sum256([]byte("popover v2"))
	want := "popover 10 " + hex.EncodeToString(sum[:]) + "\nskipped notes.txt bad_name\n"
	if r.code != exitOK || r.stdout != want {
		t.Fatalf("reload = %d %q %q, want %q", r.code, r.stdout, r.stderr, want)
	}
	var etag3 string
	eventually(t, "reload", func() bool {
		resp, body := fetch(t, "GET", base+"/s/bakeries.js", nil, "")
		etag3 = resp.Header.Get("ETag")
		return strings.Contains(body, "\npopover v2\n")
	})
	if etag3 == etag2 {
		t.Error("ETag unchanged after reload with an edited file")
	}

	if r := runChild(t, "module", "disable", "bakeries", "popover", "--db", db); r.code != exitOK {
		t.Fatalf("module disable = %d %q", r.code, r.stderr)
	}
	eventually(t, "module disable", func() bool {
		resp, _ := fetch(t, "GET", base+"/s/bakeries.js", nil, "")
		return resp.Header.Get("ETag") == etag1
	})

	if os.Geteuid() != 0 { // root can list any directory
		if err := os.Chmod(mods, 0o000); err != nil {
			t.Fatal(err)
		}
		r = runChild(t, "reload", "--db", db)
		os.Chmod(mods, 0o700)
		if r.code != exitRuntime || !strings.Contains(r.stderr, "modules_dir_unreadable") {
			t.Errorf("reload of unreadable dir = %d %q", r.code, r.stderr)
		}
		if r := runChild(t, "module", "enable", "bakeries", "popover", "--db", db); r.code != exitOK {
			t.Fatalf("enable after failed reload = %d %q", r.code, r.stderr)
		}
		eventually(t, "previous module set still served", func() bool {
			_, body := fetch(t, "GET", base+"/s/bakeries.js", nil, "")
			return strings.Contains(body, "\npopover v2\n")
		})
	}
	for _, line := range []string{"modules loaded", "caches rebuilt", "module file skipped"} {
		if !strings.Contains(logs.String(), line) {
			t.Errorf("log lacks %q", line)
		}
	}
}

// TestSubmissionEndToEnd runs a real token and submission through `up` and
// checks the row is committed when the 202 arrives.
func TestSubmissionEndToEnd(t *testing.T) {
	db := filepath.Join(t.TempDir(), "js-server.db")
	mods := t.TempDir()
	if err := os.WriteFile(filepath.Join(mods, "popover.js"), []byte("//"), 0o600); err != nil {
		t.Fatal(err)
	}
	publicAddr, _, logs, _ := startUpFull(t, db, mods)
	base := "http://" + publicAddr
	const printshops = "http://localhost:8000"
	runJSS(t, "site", "add", "printshops", "--origin", printshops, "--db", db)
	runJSS(t, "module", "enable", "printshops", "popover", "--db", db)
	eventually(t, "site add", func() bool { return tokenStatus(t, base, "printshops", printshops) == 200 })

	resp, body := fetch(t, "GET", base+"/t/printshops", http.Header{"Origin": {printshops}}, "")
	if resp.Header.Get("Access-Control-Allow-Origin") != printshops || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("token headers = %v", resp.Header)
	}
	tok, _, _ := strings.Cut(strings.TrimPrefix(body, `{"token":"`), `"`)
	time.Sleep(2100 * time.Millisecond)
	secret := "please call me back"
	resp, body = fetch(t, "POST", base+"/in/printshops/popover",
		http.Header{"Origin": {printshops}, "Content-Type": {"text/plain;charset=UTF-8"}},
		`{"t":"`+tok+`","hp":"","data":{"message":"`+secret+`","path":"/"}}`)
	if resp.StatusCode != 202 || body != `{"ok":true}` {
		t.Fatalf("submit = %d %q", resp.StatusCode, body)
	}
	raw, err := sql.Open("sqlite", "file:"+db+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var data string
	if err := raw.QueryRow("SELECT data FROM submissions").Scan(&data); err != nil {
		t.Fatalf("row not committed before 202: %v", err)
	}
	if data != `{"message":"`+secret+`","path":"/"}` {
		t.Errorf("stored data = %s", data)
	}
	for _, banned := range []string{secret, tok} {
		if strings.Contains(logs.String(), banned) {
			t.Errorf("log contains %q", banned)
		}
	}
}
