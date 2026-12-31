package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Vacuumware/js-server/internal/store"
)

// TestMain lets tests re-execute this binary as the real `jss`.
func TestMain(m *testing.M) {
	if os.Getenv("JSS_TEST_AS_MAIN") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

type result struct {
	code           int
	stdout, stderr string
}

func runJSS(t *testing.T, args ...string) result {
	t.Helper()
	var out, errb bytes.Buffer
	code := (&app{stdout: &out, stderr: &errb}).run(context.Background(), args)
	return result{code, out.String(), errb.String()}
}

// newDB creates a migrated database as `jss up` would and returns its path.
func newDB(t *testing.T) string {
	t.Helper()
	setPrivateUmask()
	path := filepath.Join(t.TempDir(), "js-server.db")
	st, err := store.OpenOrCreate(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	return path
}

func rawExec(t *testing.T, path, query string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{
		{"-h"}, {"--help"}, {"site", "-h"}, {"site", "add", "-h"}, {"site", "add", "bakeries", "--help"},
		{"site", "list", "-h"}, {"site", "origins", "--help"}, {"up", "-h"}, {"up", "--help"},
		{"module", "-h"}, {"module", "enable", "-h"}, {"module", "disable", "bakeries", "popover", "--help"},
		{"reload", "-h"}, {"reload", "--help"}, {"status", "-h"}, {"status", "--help"},
	} {
		r := runJSS(t, args...)
		if r.code != exitOK || !strings.Contains(r.stdout, "Usage:") || r.stderr != "" {
			t.Errorf("jss %v = %d, stdout %q, stderr %q", args, r.code, r.stdout, r.stderr)
		}
	}
	r := runJSS(t, "-h")
	for _, cmd := range []string{"up", "site add", "site list", "site origins", "module enable", "module disable", "reload", "export", "status"} {
		if !strings.Contains(r.stdout, cmd) {
			t.Errorf("top-level help does not list %q", cmd)
		}
	}
	if r := runJSS(t, "up", "-h"); !strings.Contains(r.stdout, "visitors choose their own IP") {
		t.Error("up help lacks the trusted proxy warning")
	}
}

func TestUsageErrorsExit2WithoutTouchingDB(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "js-server.db")
	for _, args := range [][]string{
		{},
		{"frobnicate"},
		{"modules", "enable", "bakeries", "popover"},
		{"site"},
		{"site", "remove", "bakeries"},
		{"site", "list", "--bogus"},
		{"site", "list", "extra"},
		{"site", "add"},
		{"site", "add", "a", "b"},
		{"site", "add", "Bakeries"},
		{"site", "add", "-bakeries"},
		{"site", "add", "bakeries", "--origin", "null"},
		{"site", "add", "bakeries", "--origin", "*"},
		{"site", "add", "bakeries", "--origin", "https://bakeries.example/path"},
		{"site", "add", "bakeries", "--origin"},
		{"site", "origins", "bakeries"},
		{"site", "origins"},
		{"site", "origins", "bakeries", "ftp://bakeries.example"},
		{"site", "add", "bakeries", "--origin", "https://[bakeries.example]"},
		{"site", "origins", "bakeries", "https://[127.0.0.1]"},
		{"site", "origins", "bad_name", "https://bakeries.example"},
		{"up", "--bogus"},
		{"site", "list", "--db="},
		{"site", "list", "--db", ""},
		{"site", "add", "bakeries", "--db="},
		{"site", "origins", "bakeries", "https://bakeries.example", "--db="},
		{"-help"},
		{"site", "-help"},
		{"site", "list", "-db", "x.db"},
		{"site", "list", "--help=1"},
		{"site", "list", "-h=1"},
		{"site", "list", "--"},
		{"site", "list", "--db", "a.db", "--db", "b.db"},
		{"site", "list", "--db", "bäckerei.db"},
		{"site", "list", "--db", "a\nb.db"},
		{"site", "add", "bakeries", "--origin", "https://İ.example"},
		{"site", "origins", "bakeries", "https://İ.example"},
		{"site", "add", "bakeries", "--origin", "HTTPS://bakeries.example"},
		{"site", "add", "bakeries", "--origin", "https://Bakeries.example"},
		{"site", "add", "bakeries", "--origin", "https://bakeries.example:443"},
		{"site", "add", "bakeries", "--origin", "http://bakeries.example:80"},
		{"site", "add", "bakeries", "--origin", "https://bakeries.example/"},
		{"site", "add", "bakeries", "--origin", "https://bakeries.example", "--origin", "https://bakeries.example"},
		{"site", "origins", "bakeries", "https://bakeries.example", "https://bakeries.example"},
		{"site", "add", "bäckerei"},
	} {
		full := append(append([]string{}, args...), "--db", db)
		if len(args) == 0 || strings.HasPrefix(args[len(args)-1], "--db") || args[len(args)-1] == "" {
			full = args
		}
		r := runJSS(t, full...)
		if r.code != exitUsage {
			t.Errorf("jss %v = %d, want 2 (stderr %q)", full, r.code, r.stderr)
		}
		if lines := strings.Count(r.stderr, "\n"); !strings.HasPrefix(r.stderr, "jss: ") || lines < 2 || !strings.Contains(r.stderr, "usage:") {
			t.Errorf("jss %v stderr = %q, want one-line error and short usage", full, r.stderr)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("usage errors touched the directory: %v", entries)
	}
}

func TestHelpChecksOtherArgsFirst(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "js-server.db")
	for _, args := range [][]string{
		{"up", "--db", db, "--help"},
		{"site", "list", "--db=" + db, "-h"},
		{"site", "add", "bakeries", "--origin", "https://bakeries.example", "--origin", "https://florists.example", "-h", "--db", db},
		{"up", "-h"},
		{"site", "add", "--help"},
		{"site", "origins", "bakeries", "-h"},
	} {
		if r := runJSS(t, args...); r.code != exitOK || !strings.Contains(r.stdout, "Usage:") || r.stderr != "" {
			t.Errorf("jss %v = %d, stdout %q, stderr %q", args, r.code, r.stdout, r.stderr)
		}
	}
	for _, args := range [][]string{
		{"-h", "-h"},
		{"--help", "site"},
		{"-h", "--db", db},
		{"site", "-h", "list"},
		{"site", "--help", "--unknown"},
		{"up", "--help", "--help"},
		{"up", "-h", "--help"},
		{"up", "--help", "--unknown"},
		{"up", "--help", "--db", db, "--db", db},
		{"up", "--help", "--db"},
		{"site", "list", "--help", "--unknown"},
		{"site", "list", "--unknown", "-h"},
		{"site", "list", "-h", "--help=1"},
		{"site", "add", "bakeries", "-h", "--db", db, "--db", db},
		{"site", "origins", "--help", "-x"},
		{"up", "--help", "--status-hosts", "localhost:abc"},
		{"up", "--help", "--public-addr", "bad host:8080"},
		{"up", "--help", "--status-addr", "0.0.0.0:8081"},
		{"up", "--help", "--modules-dir="},
		{"up", "--help", "--public-url", "http://bakeries.example"},
		{"up", "--help", "extra"},
		{"site", "list", "--help", "--db="},
		{"site", "list", "--help", "extra"},
		{"site", "add", "Bakeries", "-h"},
		{"site", "add", "bakeries", "florists", "-h"},
		{"site", "add", "-h", "--origin", "https://bakeries.example/"},
		{"site", "origins", "Bakeries", "-h"},
		{"site", "origins", "bakeries", "https://BAKERIES.example", "-h"},
	} {
		r := runJSS(t, args...)
		if r.code != exitUsage || r.stdout != "" || !strings.HasPrefix(r.stderr, "jss: ") {
			t.Errorf("jss %v = %d, stdout %q, stderr %q; want 2 with error on stderr", args, r.code, r.stdout, r.stderr)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("help touched the directory: %v", entries)
	}
}

func TestTooManyOrigins(t *testing.T) {
	args := []string{"site", "add", "bakeries", "--db", filepath.Join(t.TempDir(), "x.db")}
	for i := 0; i < 21; i++ {
		args = append(args, "--origin", "https://b"+strings.Repeat("a", i+1)+".example")
	}
	if r := runJSS(t, args...); r.code != exitUsage {
		t.Errorf("21 origins = %d, want 2", r.code)
	}
}

func TestMissingDatabase(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "js-server.db")
	for _, args := range [][]string{
		{"site", "list"},
		{"site", "add", "bakeries", "--origin", "https://bakeries.example"},
		{"site", "origins", "bakeries", "https://bakeries.example"},
	} {
		r := runJSS(t, append(args, "--db", db)...)
		if r.code != exitRuntime || !strings.Contains(r.stderr, "run `jss up` first") {
			t.Errorf("jss %v = %d %q, want 1 with hint", args, r.code, r.stderr)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("non-up commands created files: %v", entries)
	}
}

func TestUnsafeDatabaseModeRefused(t *testing.T) {
	db := newDB(t)
	if err := os.Chmod(db, 0o644); err != nil {
		t.Fatal(err)
	}
	if r := runJSS(t, "site", "list", "--db", db); r.code != exitRuntime {
		t.Errorf("site list on 0644 = %d, want 1", r.code)
	}
	modules := t.TempDir()
	pub, st := freeAddrs(t)
	r := runJSS(t, "up", "--db", db, "--modules-dir", modules, "--public-addr", pub, "--status-addr", st)
	if r.code != exitRuntime {
		t.Errorf("up on 0644 = %d, want 1", r.code)
	}
}

func TestSiteCommands(t *testing.T) {
	db := newDB(t)
	steps := []struct {
		args []string
		code int
	}{
		{[]string{"site", "add", "printshops", "--origin=https://printshops.example", "--origin", "http://localhost:8000"}, exitOK},
		{[]string{"site", "add", "--origin", "https://bakeries.example", "bakeries"}, exitOK},
		{[]string{"site", "add", "florists"}, exitOK},
		{[]string{"site", "add", "florists"}, exitRuntime},
		{[]string{"site", "origins", "barbershops", "https://barbershops.example"}, exitRuntime},
		{[]string{"site", "origins", "bakeries", "https://www.bakeries.example", "https://bakeries.example"}, exitOK},
	}
	for _, s := range steps {
		if r := runJSS(t, append(s.args, "--db", db)...); r.code != s.code {
			t.Errorf("jss %v = %d %q, want %d", s.args, r.code, r.stderr, s.code)
		}
	}
	rawExec(t, db, "INSERT INTO site_modules (site, module) VALUES ('printshops', 'popover'), ('printshops', 'banner')")
	r := runJSS(t, "site", "list", "--db", db)
	want := "bakeries\thttps://bakeries.example,https://www.bakeries.example\t\n" +
		"florists\t\t\n" +
		"printshops\thttp://localhost:8000,https://printshops.example\tbanner,popover\n"
	if r.code != exitOK || r.stdout != want {
		t.Errorf("site list = %d\n%q\nwant\n%q", r.code, r.stdout, want)
	}
}

func TestSiteListSafeText(t *testing.T) {
	db := newDB(t)
	if r := runJSS(t, "site", "add", "bakeries", "--db", db); r.code != exitOK {
		t.Fatal(r.stderr)
	}
	evil := "https://x\x1b[2J\u009b\x7f\u2028\u202e.example"
	rawExec(t, db, "INSERT INTO site_origins (site, origin) VALUES ('bakeries', ?)", evil)
	r := runJSS(t, "site", "list", "--db", db)
	if r.code != exitOK {
		t.Fatal(r.stderr)
	}
	want := `https://x\u001b[2J\u009b\u007f\u2028\u202e.example`
	if !strings.Contains(r.stdout, want) {
		t.Errorf("site list = %q, want it to contain %q", r.stdout, want)
	}
	for _, raw := range []string{"\x1b", "\u009b", "\x7f", "\u2028", "\u202e"} {
		if strings.Contains(r.stdout, raw) {
			t.Errorf("site list output contains raw %q", raw)
		}
	}
}

func TestUpFlagValidation(t *testing.T) {
	modules := t.TempDir()
	dbDir := t.TempDir()
	dbRoot := t.TempDir()
	base := []string{"up", "--db", filepath.Join(dbDir, "js-server.db"), "--modules-dir", modules}
	badValues := map[string][]string{
		"--public-addr": {"8080", "", ":", ":8080", "127.0.0.1:", "127.0.0.1:abc", "127.0.0.1:65536", "127.0.0.1:-1",
			"127.0.0.1:+80", "bad host:8080", "bad/host:8080", "::1:8080", "[::1:8080", "[127.0.0.1]:8080",
			"[bakeries.example]:8080", "bakeries..example:8080", "bäckerei.example:8080", "[]:8080", "[]:",
			"-bad.example:8080", "bakeries-.example:8080", "bakeries.-example:8080", ".bakeries.example:8080",
			"bakeries.example.:8080", strings.Repeat("a", 64) + ".example:8080",
			strings.Repeat("a.", 127) + "aa:8080", "127.0.0.1:0", "127.0.0.1:08080", "bakeries.example:8080",
			"LOCALHOST:8080", "[::1%bad host]:8080", "[fe80::1%eth0]:8080", "[::1]"},
		"--status-addr": {"[0:0:0:0:0:0:0:1]:8081", "[::FFFF:127.0.0.1]:8081", "0.0.0.0:8081", "[::]:8081", ":8081", "localhost:8081", "10.0.0.5:8081",
			"100.101.102.103:8081", "203.0.113.5:8081", "[fe80::1]:8081", "127.0.0.1", "127.0.0.1:abc",
			"127.0.0.1:65536", "127.0.0.1:+80", "127.0.0.1:", "[127.0.0.1]:8081", "[::1:8081", "[]:8081", "::1:8081", "",
			"127.0.0.1:0", "127.0.0.1:08081", "[::1%lo]:8081", "[::1%bad host]:8081"},
		"--status-hosts": {"a,,b", ",", "localhost:abc", "localhost:", "localhost:65536", "[::1", "::1",
			"[::1]:abc", "[127.0.0.1]", "[florists.example]:8081", "bad host", "florists.example/x",
			"florists..example", "florists.example:80:80", "localhost:8081,localhost:abc",
			"-florists.example", "florists-.example:8081", strings.Repeat("a", 64) + ".example",
			"[::1%bad host]:8081", "[::1%lo]", "florists_one.example", "user@localhost:8081", "localhost:08081",
			"localhost:0", "florists.example.", "%6cocalhost:8081", "", " localhost:8081", "localhost:8081 ",
			"Phone-Host.tailnet.ts.net", "LOCALHOST:8081", "localhost:8081, [::1]:8081"},
		"--db":          {"", "bäckerei.db", "a\x00b", "a\nb"},
		"--modules-dir": {"", "bäckerei", "a\tb"},
		"--trusted-proxies": {"", "10.0.0.1", "10.0.0.0/8,", "10.0.0.0/33", "fe80::/10%eth0", "printshops",
			"10.1.2.3/8", "10.0.0.0/8, ::1/128", "2001:DB8::/32", "[::1]/128", "10.0.0.0/08"},
		"--client-ip-header": {"X-Real-IP", "", "CF-Connecting-IP,X-Forwarded-For", "cf-connecting-ip", "X-FORWARDED-FOR"},
		"--public-url": {"http://js.example.com", "js.example.com", "https://js.example.com/x",
			"https://js.example.com?x=1", "https://js.example.com#x", "https://user@js.example.com",
			"https://js.example.com/", "https://[js.example.com]", "https://js.example.com:abc", "",
			"https://İ.example", "https://JS.example.com", "HTTPS://js.example.com"},
	}
	for flagName, values := range badValues {
		for _, v := range values {
			t.Run(flagName+"="+v, func(t *testing.T) {
				// Not t.TempDir: the subtest name may hold non-ASCII, which --db rejects.
				dbDir, err := os.MkdirTemp(dbRoot, "case")
				if err != nil {
					t.Fatal(err)
				}
				args := []string{"up", "--db", filepath.Join(dbDir, "js-server.db"), "--modules-dir", modules, flagName, v}
				r := runJSS(t, args...)
				if r.code != exitUsage {
					t.Errorf("exit %d, want 2 (stderr %q)", r.code, r.stderr)
				}
				if !strings.Contains(r.stderr, flagName) {
					t.Errorf("message %q does not name the flag", r.stderr)
				}
				if entries, _ := os.ReadDir(dbDir); len(entries) != 0 {
					t.Errorf("usage error touched the database directory: %v", entries)
				}
			})
		}
	}
	for _, args := range [][]string{{"extra-arg"}, {"--no-such-flag"}, {"--public-addr"}, {"-modules-dir", modules},
		{"--public-addr", "127.0.0.1:8080", "--public-addr", "127.0.0.1:8082"}} {
		if r := runJSS(t, append(append([]string{}, base...), args...)...); r.code != exitUsage {
			t.Errorf("up %v = %d, want 2", args, r.code)
		}
	}
	if entries, _ := os.ReadDir(dbDir); len(entries) != 0 {
		t.Errorf("up usage errors touched the database directory: %v", entries)
	}

	for _, h := range []string{"localhost", "localhost:8081", "127.0.0.2:8081", "[::1]:8081", "[::1]",
		"phone-host.tailnet.ts.net", "phone-host.tailnet.ts.net:443", "localhost:8081,[::1]:8081"} {
		if _, err := (&app{stdout: io.Discard, stderr: io.Discard}).parseUp(append(base[1:], "--status-hosts", h)); err != nil {
			t.Errorf("--status-hosts %s refused: %v", h, err)
		}
	}
	for _, a := range []string{"127.0.0.1:8080", "[::1]:8080", "0.0.0.0:80", "[::]:80", "localhost:8080"} {
		if _, err := (&app{stdout: io.Discard, stderr: io.Discard}).parseUp(append(base[1:], "--public-addr", a)); err != nil {
			t.Errorf("--public-addr %s refused: %v", a, err)
		}
	}
	if r := runJSS(t, "up", "--db", filepath.Join(t.TempDir(), "x.db")); r.code != exitUsage || !strings.Contains(r.stderr, "--modules-dir") {
		t.Errorf("up without --modules-dir = %d %q", r.code, r.stderr)
	}

	for _, u := range []string{"https://js.example.com", "https://js.example.com:8443", "https://js.example.com:443", "https://[2001:db8::1]:8443"} {
		if _, err := (&app{stdout: io.Discard, stderr: io.Discard}).parseUp(append(base[1:], "--public-url", u)); err != nil {
			t.Errorf("--public-url %s refused: %v", u, err)
		}
	}
	for _, a := range []string{"127.0.0.1:8081", "127.0.0.2:8081", "[::1]:8081", "[::ffff:127.0.0.1]:8081", "[::ffff:7f00:1]:8081"} {
		if _, err := (&app{stdout: io.Discard, stderr: io.Discard}).parseUp(append(base[1:], "--status-addr", a)); err != nil {
			t.Errorf("--status-addr %s refused: %v", a, err)
		}
	}
}

func TestUpModulesDirChecked(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "popover.js")
	if err := os.WriteFile(file, []byte("//"), 0o600); err != nil {
		t.Fatal(err)
	}
	dirs := []string{filepath.Join(dir, "missing"), file}
	if os.Geteuid() != 0 { // root can list any directory
		unreadable := filepath.Join(dir, "unreadable")
		if err := os.Mkdir(unreadable, 0o300); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(unreadable, 0o700) })
		dirs = append(dirs, unreadable)
	}
	for _, m := range dirs {
		pub, st := freeAddrs(t)
		r := runJSS(t, "up", "--db", filepath.Join(t.TempDir(), "js-server.db"), "--modules-dir", m,
			"--public-addr", pub, "--status-addr", st)
		if r.code != exitRuntime {
			t.Errorf("--modules-dir %s = %d, want 1", m, r.code)
		}
	}
}

func TestUpBindFailure(t *testing.T) {
	_, st := freeAddrs(t)
	r := runJSS(t, "up", "--db", filepath.Join(t.TempDir(), "js-server.db"), "--modules-dir", t.TempDir(),
		"--public-addr", "192.0.2.1:8080", "--status-addr", st)
	if r.code != exitRuntime {
		t.Errorf("unbindable --public-addr = %d, want 1", r.code)
	}
}

// freeAddrs returns two loopback addresses whose ports were free a moment
// ago; listen addresses must name a port from 1 to 65535.
func freeAddrs(t *testing.T) (string, string) {
	t.Helper()
	var addrs [2]string
	for i := range addrs {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		addrs[i] = ln.Addr().String()
	}
	return addrs[0], addrs[1]
}

// startUp runs `jss up` in-process and returns its addresses, its log, and a
// stop function that returns the exit code.
func startUp(t *testing.T, extra ...string) (publicAddr, statusAddr string, logs *syncBuffer, stop func() int) {
	t.Helper()
	return startUpDB(t, filepath.Join(t.TempDir(), "js-server.db"), extra...)
}

func startUpDB(t *testing.T, db string, extra ...string) (publicAddr, statusAddr string, logs *syncBuffer, stop func() int) {
	t.Helper()
	return startUpFull(t, db, t.TempDir(), extra...)
}

func startUpFull(t *testing.T, db, modulesDir string, extra ...string) (publicAddr, statusAddr string, logs *syncBuffer, stop func() int) {
	t.Helper()
	pub, st := freeAddrs(t)
	args := append([]string{"up", "--db", db, "--modules-dir", modulesDir,
		"--public-addr", pub, "--status-addr", st}, extra...)
	logs = &syncBuffer{}
	ready := make(chan [2]string, 1)
	a := &app{stdout: io.Discard, stderr: logs, ready: func(p, s string) { ready <- [2]string{p, s} }}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- a.run(ctx, args) }()
	select {
	case addrs := <-ready:
		publicAddr, statusAddr = addrs[0], addrs[1]
	case code := <-done:
		cancel()
		t.Fatalf("up exited %d: %s", code, logs.String())
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("up did not start")
	}
	stopped := false
	stop = func() int {
		if stopped {
			return -1
		}
		stopped = true
		cancel()
		select {
		case code := <-done:
			return code
		case <-time.After(15 * time.Second):
			t.Fatal("up did not shut down")
			return -1
		}
	}
	t.Cleanup(func() { stop() })
	return publicAddr, statusAddr, logs, stop
}

func get(t *testing.T, method, url, host string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func TestUpServesBothListeners(t *testing.T) {
	publicAddr, statusAddr, logs, stop := startUp(t)

	resp, body := get(t, "GET", "http://"+publicAddr+"/healthz", "")
	if resp.StatusCode != 200 || body != "ok" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("healthz = %d %q %v", resp.StatusCode, body, resp.Header)
	}
	for _, p := range []string{"/", "/style.css", "/export.jsonl", "/debug/pprof/", "/debug/vars"} {
		resp, body := get(t, "GET", "http://"+publicAddr+p, "")
		if resp.StatusCode != 404 || body != `{"error":"not_found"}` {
			t.Errorf("public %s = %d %q", p, resp.StatusCode, body)
		}
	}

	_, port, _ := strings.Cut(statusAddr, ":")
	for host, want := range map[string]int{
		"127.0.0.1:" + port: 200,
		"localhost:" + port: 200,
		"[::1]:" + port:     200,
		"127.0.0.2:" + port: 403,
		"evil.example":      403,
	} {
		resp, _ := get(t, "GET", "http://"+statusAddr+"/", host)
		if resp.StatusCode != want {
			t.Errorf("status Host %q = %d, want %d", host, resp.StatusCode, want)
		}
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Cross-Origin-Resource-Policy") != "same-origin" {
			t.Errorf("status Host %q headers = %v", host, resp.Header)
		}
	}
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH", "OPTIONS"} {
		resp, _ := get(t, m, "http://"+statusAddr+"/", "")
		if resp.StatusCode != 405 || resp.Header.Get("Allow") != "GET, HEAD" {
			t.Errorf("status %s = %d Allow=%q", m, resp.StatusCode, resp.Header.Get("Allow"))
		}
	}
	resp, _ = get(t, "GET", "http://"+statusAddr+"/healthz", "")
	if resp.StatusCode != 404 {
		t.Errorf("/healthz on status listener = %d, want 404", resp.StatusCode)
	}

	if code := stop(); code != exitOK {
		t.Errorf("up exit code = %d, want 0", code)
	}
	if !strings.Contains(logs.String(), "--trusted-proxies is empty") {
		t.Errorf("missing trusted proxy warning in log:\n%s", logs.String())
	}
}

// rawRequest sends a request line that http.Client cannot express, such as
// "OPTIONS *", and returns the parsed response.
func rawRequest(t *testing.T, addr, requestLine, host string) (*http.Response, string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(conn, requestLine+"\r\nHost: "+host+"\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

// TestUpOptionsAsterisk checks that "OPTIONS *" reaches each listener's
// handler instead of net/http's built-in 200 reply.
func TestUpOptionsAsterisk(t *testing.T) {
	publicAddr, statusAddr, _, _ := startUp(t)

	resp, body := rawRequest(t, publicAddr, "OPTIONS * HTTP/1.1", publicAddr)
	if resp.StatusCode != 404 || body != `{"error":"not_found"}` || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("public OPTIONS * = %d %q %v", resp.StatusCode, body, resp.Header)
	}

	for host, want := range map[string]int{statusAddr: 405, "evil.example": 403} {
		resp, _ := rawRequest(t, statusAddr, "OPTIONS * HTTP/1.1", host)
		h := resp.Header
		if resp.StatusCode != want || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Cross-Origin-Resource-Policy") != "same-origin" || h.Get("Cache-Control") != "no-store" {
			t.Errorf("status OPTIONS * Host %q = %d (want %d) %v", host, resp.StatusCode, want, h)
		}
	}
}

func TestUpStatusHostsFlag(t *testing.T) {
	_, statusAddr, logs, _ := startUp(t, "--status-hosts", "phone-host.tailnet.ts.net,127.0.0.2:9", "--trusted-proxies", "127.0.0.1/32,::1/128")
	if resp, _ := get(t, "GET", "http://"+statusAddr+"/", "phone-host.tailnet.ts.net"); resp.StatusCode != 200 {
		t.Errorf("listed host = %d, want 200", resp.StatusCode)
	}
	if resp, _ := get(t, "GET", "http://"+statusAddr+"/", "Phone-Host.Tailnet.ts.net"); resp.StatusCode != 200 {
		t.Errorf("listed host in mixed case = %d, want 200", resp.StatusCode)
	}
	if resp, _ := get(t, "GET", "http://"+statusAddr+"/", statusAddr); resp.StatusCode != 403 {
		t.Errorf("default host with explicit --status-hosts = %d, want 403", resp.StatusCode)
	}
	if strings.Contains(logs.String(), "--trusted-proxies is empty") {
		t.Error("warning logged although --trusted-proxies is set")
	}
}

func TestUpStatusHostsKeepConfiguredSpelling(t *testing.T) {
	_, statusAddr, _, _ := startUp(t, "--status-hosts", "[0:0:0:0:0:0:0:1]:8081")
	if resp, _ := get(t, "GET", "http://"+statusAddr+"/", "[0:0:0:0:0:0:0:1]:8081"); resp.StatusCode != 200 {
		t.Errorf("configured IPv6 spelling = %d, want 200", resp.StatusCode)
	}
	if resp, _ := get(t, "GET", "http://"+statusAddr+"/", "[::1]:8081"); resp.StatusCode != 403 {
		t.Errorf("other IPv6 spelling = %d, want 403", resp.StatusCode)
	}
}

func TestUpCreatesPrivateDatabase(t *testing.T) {
	db := filepath.Join(t.TempDir(), "js-server.db")
	_, _, _, stop := startUpDB(t, db)
	if r := runJSS(t, "site", "add", "barbershops", "--origin", "https://barbershops.example", "--db", db); r.code != exitOK {
		t.Fatalf("site add while up runs = %d %q", r.code, r.stderr)
	}
	for _, p := range []string{db, db + "-wal", db + "-shm"} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s mode = %v", filepath.Base(p), fi.Mode().Perm())
		}
	}
	if code := stop(); code != exitOK {
		t.Errorf("up exit = %d", code)
	}
	if r := runJSS(t, "site", "list", "--db", db); r.code != exitOK || !strings.HasPrefix(r.stdout, "barbershops\t") {
		t.Errorf("site list after up = %d %q", r.code, r.stdout)
	}
}

func TestUpRefusesNewerSchema(t *testing.T) {
	db := newDB(t)
	rawExec(t, db, "PRAGMA user_version = 2")
	pub, st := freeAddrs(t)
	r := runJSS(t, "up", "--db", db, "--modules-dir", t.TempDir(), "--public-addr", pub, "--status-addr", st)
	if r.code != exitRuntime {
		t.Errorf("up on newer schema = %d, want 1", r.code)
	}
	if r := runJSS(t, "site", "list", "--db", db); r.code != exitRuntime {
		t.Errorf("site list on newer schema = %d, want 1", r.code)
	}
}

// TestUpGracefulShutdownOnSIGTERM runs the real binary in a child process.
func TestUpGracefulShutdownOnSIGTERM(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	pub, st := freeAddrs(t)
	cmd := exec.Command(exe, "up", "--db", filepath.Join(dir, "js-server.db"), "--modules-dir", dir,
		"--public-addr", pub, "--status-addr", st)
	cmd.Env = append(os.Environ(), "JSS_TEST_AS_MAIN=1")
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()

	addrRE := regexp.MustCompile(`public_addr=(\S+)`)
	sc := bufio.NewScanner(stderr)
	var publicAddr string
	for sc.Scan() {
		if m := addrRE.FindStringSubmatch(sc.Text()); m != nil {
			publicAddr = m[1]
			break
		}
	}
	if publicAddr == "" {
		t.Fatal("no startup log line")
	}
	go io.Copy(io.Discard, stderr)
	var resp *http.Response
	for i := 0; i < 50; i++ {
		if resp, err = http.Get("http://" + publicAddr + "/healthz"); err == nil {
			resp.Body.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz: %v", err)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("up after SIGTERM: %v, want exit 0", err)
	}
}

// syncBuffer is a bytes.Buffer safe for concurrent writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
