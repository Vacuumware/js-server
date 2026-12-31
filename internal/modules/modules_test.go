package modules

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadSkipReasons(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "modules")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(parent, "secret.js"), []byte("outside"))
	write(t, filepath.Join(dir, "popover.js"), []byte("popover();"))
	write(t, filepath.Join(dir, "a-1.js"), []byte("a();"))
	write(t, filepath.Join(dir, strings.Repeat("m", 32)+".js"), []byte("m();"))
	write(t, filepath.Join(dir, "max.js"), bytes.Repeat([]byte("x"), MaxFileSize))
	write(t, filepath.Join(dir, "huge.js"), bytes.Repeat([]byte("x"), MaxFileSize+1))
	write(t, filepath.Join(dir, "latin1.js"), []byte("caf\xe9"))
	for _, bad := range []string{"README.md", "Popover.js", "-x.js", "x_y.js", "a b.js", ".js", "popover.js.bak",
		"popover.JS", "popover", ".hidden.js", "bäckerei.js", "x\x1b[2J.js", strings.Repeat("m", 33) + ".js"} {
		write(t, filepath.Join(dir, bad), []byte("bad"))
	}
	if err := os.Mkdir(filepath.Join(dir, "sub.js"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "sub.js", "inner.js"), []byte("inner"))
	links := map[string]string{
		"inside.js":      "popover.js",
		"escape.js":      "../secret.js",
		"absolute.js":    filepath.Join(parent, "secret.js"),
		"etc.js":         "/etc/hostname",
		"dangling.js":    "missing.js",
		"subinside.js":   "sub.js/inner.js",
		"loopdir.js":     ".",
		"outsidedir.js":  "..",
		"escape-dang.js": "../missing.js",
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}

	res, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"popover.js": StatusLoaded, "a-1.js": StatusLoaded, strings.Repeat("m", 32) + ".js": StatusLoaded,
		"max.js": StatusLoaded, "inside.js": StatusLoaded, "subinside.js": StatusLoaded,
		"huge.js": StatusTooLarge, "latin1.js": StatusNotUTF8,
		"README.md": StatusBadName, "Popover.js": StatusBadName, "-x.js": StatusBadName, "x_y.js": StatusBadName,
		"a b.js": StatusBadName, ".js": StatusBadName, "popover.js.bak": StatusBadName, "popover.JS": StatusBadName,
		"popover": StatusBadName, ".hidden.js": StatusBadName, "bäckerei.js": StatusBadName, "x\x1b[2J.js": StatusBadName,
		strings.Repeat("m", 33) + ".js": StatusBadName,
		"sub.js":                        StatusNotRegular, "loopdir.js": StatusNotRegular,
		"escape.js": StatusOutsideDir, "absolute.js": StatusOutsideDir, "etc.js": StatusOutsideDir,
		"outsidedir.js": StatusOutsideDir, "escape-dang.js": StatusOutsideDir,
		"dangling.js": StatusReadError,
	}
	got := map[string]string{}
	for i, f := range res.Files {
		got[f.File] = f.Status
		if i > 0 && res.Files[i-1].File >= f.File {
			t.Errorf("files not sorted: %q before %q", res.Files[i-1].File, f.File)
		}
		if f.Status != StatusLoaded && (f.Bytes != 0 || f.SHA256 != "") {
			t.Errorf("skipped %q has bytes or hash: %+v", f.File, f)
		}
	}
	for file, status := range want {
		if got[file] != status {
			t.Errorf("%q = %q, want %q", file, got[file], status)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d files, want %d: %v", len(got), len(want), got)
	}

	var loaded []string
	for _, m := range res.Modules {
		loaded = append(loaded, m.Name)
		if bytes.Contains(m.Source, []byte("outside")) {
			t.Errorf("module %s read a file outside the folder", m.Name)
		}
	}
	wantLoaded := "a-1,inside,max," + strings.Repeat("m", 32) + ",popover,subinside"
	if strings.Join(loaded, ",") != wantLoaded {
		t.Errorf("loaded = %v, want %s", loaded, wantLoaded)
	}
	sum := sha256.Sum256([]byte("popover();"))
	for _, f := range res.Files {
		if f.File == "popover.js" && (f.Bytes != 10 || f.SHA256 != hex.EncodeToString(sum[:])) {
			t.Errorf("popover.js = %+v", f)
		}
	}
}

func TestLoadUnreadableDir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	write(t, file, nil)
	for _, d := range []string{filepath.Join(dir, "missing"), file} {
		if _, err := Load(d); !errors.Is(err, ErrUnreadable) {
			t.Errorf("Load(%s) = %v", d, err)
		}
	}
	if os.Geteuid() != 0 { // root can list any directory
		locked := filepath.Join(dir, "locked")
		if err := os.Mkdir(locked, 0o300); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(locked, 0o700) })
		if _, err := Load(locked); !errors.Is(err, ErrUnreadable) {
			t.Errorf("Load(unlistable) = %v", err)
		}
	}
	res, err := Load(t.TempDir())
	if err != nil || len(res.Files) != 0 || len(res.Modules) != 0 {
		t.Errorf("empty dir = %+v %v", res, err)
	}
}

func TestLoadUnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read any file")
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "locked.js"), []byte("x"))
	if err := os.Chmod(filepath.Join(dir, "locked.js"), 0o000); err != nil {
		t.Fatal(err)
	}
	res, err := Load(dir)
	if err != nil || len(res.Files) != 1 || res.Files[0].Status != StatusReadError {
		t.Errorf("unreadable file = %+v %v", res, err)
	}
}

func TestModuleName(t *testing.T) {
	for file, want := range map[string]string{"popover.js": "popover", "a.js": "a", "0-9.js": "0-9"} {
		if got, ok := ModuleName(file); !ok || got != want {
			t.Errorf("ModuleName(%q) = %q %v", file, got, ok)
		}
	}
	for _, file := range []string{"popover", "popover.JS", ".js", "Popover.js", "popover.js ", "pop/over.js", "../x.js", "popover.mjs"} {
		if _, ok := ModuleName(file); ok {
			t.Errorf("ModuleName(%q) accepted", file)
		}
	}
}

func TestAssembleLayout(t *testing.T) {
	mods := []Module{
		{Name: "banner", Source: []byte("show(); // trailing comment")},
		{Name: "popover", Source: []byte("open();\n")},
	}
	got := string(Assemble("bakeries", mods))
	want := "/* js-server: bakeries */\n" +
		"(function () {\n" +
		"var JSS_SITE = \"bakeries\";\n" +
		strings.TrimSuffix(string(runtimeJS), "\n") + "\n" +
		"/* module: banner */\n" +
		"(function (jss) {\n" +
		"show(); // trailing comment\n" +
		"})(jss(\"banner\"));\n" +
		"/* module: popover */\n" +
		"(function (jss) {\n" +
		"open();\n\n" +
		"})(jss(\"popover\"));\n" +
		"})();\n"
	if got != want {
		t.Errorf("Assemble =\n%s\nwant\n%s", got, want)
	}
	runtimeOnly := string(Assemble("florists", nil))
	if runtimeOnly != "/* js-server: florists */\n(function () {\nvar JSS_SITE = \"florists\";\n"+
		strings.TrimSuffix(string(runtimeJS), "\n")+"\n})();\n" {
		t.Errorf("runtime-only script =\n%s", runtimeOnly)
	}
	if e := ETag([]byte(got)); len(e) != 66 || e[0] != '"' || e[65] != '"' || e != ETag([]byte(got)) || e == ETag([]byte(runtimeOnly)) {
		t.Errorf("ETag = %s", e)
	}
}

// TestRuntimeIsCSPSafe checks the runtime header for constructs a strict
// Content-Security-Policy or the spec forbids.
func TestRuntimeIsCSPSafe(t *testing.T) {
	src := string(runtimeJS)
	for _, banned := range []string{"eval(", "new Function", "Function(", "document.cookie", "localStorage",
		"sessionStorage", "sendBeacon", "innerHTML", "document.write", "setAttribute(\"style\"", ".submit(",
		"new Image", "=>", "let ", "const ", "`", "XMLHttpRequest", "window."} {
		if strings.Contains(src, banned) {
			t.Errorf("runtime.js contains %q", banned)
		}
	}
	for _, required := range []string{"document.currentScript", `mode: "cors"`, `credentials: "omit"`,
		`referrerPolicy: "no-referrer"`, `method: "POST"`, "keepalive: true", `"Content-Type": "text/plain;charset=UTF-8"`,
		"var jss = function (moduleName)", "warm:", "send:", "min_age_ms", "max_age_ms", "60000",
		"status === 403", "status === 429", `"/t/" + JSS_SITE`, `"/in/" + JSS_SITE + "/" + moduleName`} {
		if !strings.Contains(src, required) {
			t.Errorf("runtime.js lacks %q", required)
		}
	}
}

// TestExamplePopover checks the starter module loads and stays CSP safe.
func TestExamplePopover(t *testing.T) {
	res, err := Load(filepath.Join("..", "..", "examples"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Modules) != 1 || res.Modules[0].Name != "popover" {
		t.Fatalf("examples = %+v", res.Files)
	}
	src := string(res.Modules[0].Source)
	for _, banned := range []string{"eval(", "new Function", "innerHTML", "cookie", "Storage", "sendBeacon",
		"setAttribute(\"style\"", "cssText", "<style", "=>", "let ", "const ", "`"} {
		if strings.Contains(src, banned) {
			t.Errorf("popover.js contains %q", banned)
		}
	}
	for _, required := range []string{"jss.warm()", "jss.send(", "hp: honeypot.value", "tabIndex = -1",
		`autocomplete = "off"`, `"aria-hidden", "true"`, "message: text", "path: location.pathname",
		"MAX_LENGTH = 2000", "createElement", "textContent"} {
		if !strings.Contains(src, required) {
			t.Errorf("popover.js lacks %q", required)
		}
	}
}
