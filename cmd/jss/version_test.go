package main

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func TestVersionCommandWithoutDatabase(t *testing.T) {
	t.Chdir(t.TempDir())
	r := runJSS(t, "version")
	if r.code != exitOK || r.stderr != "" {
		t.Fatalf("jss version = %d, stderr %q", r.code, r.stderr)
	}
	if !strings.HasPrefix(r.stdout, "jss ") || !strings.HasSuffix(r.stdout, "\n") || strings.Count(r.stdout, "\n") != 1 {
		t.Errorf("stdout %q, want one line starting with \"jss \"", r.stdout)
	}
	info, _ := debug.ReadBuildInfo()
	if want := versionLine(info) + "\n"; r.stdout != want {
		t.Errorf("stdout %q, want %q", r.stdout, want)
	}
	if _, err := os.Stat(filepath.Join(".", defaultDB)); !os.IsNotExist(err) {
		t.Errorf("jss version touched the database: %v", err)
	}
}

func TestVersionHelp(t *testing.T) {
	for _, args := range [][]string{{"version", "-h"}, {"version", "--help"}} {
		r := runJSS(t, args...)
		if r.code != exitOK || !strings.Contains(r.stdout, "jss version") || r.stderr != "" {
			t.Errorf("jss %v = %d, stdout %q, stderr %q", args, r.code, r.stdout, r.stderr)
		}
	}
	if r := runJSS(t, "-h"); !strings.Contains(r.stdout, "\n  version ") {
		t.Errorf("top-level help does not list version: %q", r.stdout)
	}
}

func TestVersionUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"version", "extra"}, {"version", "--db", "x.db"}, {"version", "--version"},
		{"version", "-v"}, {"version", "-h", "-h"}, {"--version"},
	} {
		r := runJSS(t, args...)
		if r.code != exitUsage || r.stdout != "" || !strings.HasPrefix(r.stderr, "jss: ") {
			t.Errorf("jss %v = %d, stdout %q, stderr %q", args, r.code, r.stdout, r.stderr)
		}
	}
}

func TestVersionLine(t *testing.T) {
	const rev = "7cae61c81ce8c670517903b777f102382e9420f3"
	const when = "2026-12-31T12:00:00Z"
	settings := func(kv ...string) []debug.BuildSetting {
		var s []debug.BuildSetting
		for i := 0; i < len(kv); i += 2 {
			s = append(s, debug.BuildSetting{Key: kv[i], Value: kv[i+1]})
		}
		return s
	}
	info := func(version string, s []debug.BuildSetting) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: "github.com/Vacuumware/js-server", Version: version}, Settings: s}
	}
	for _, tc := range []struct {
		name string
		info *debug.BuildInfo
		want string
	}{
		{"full", info("v1.0.0", settings("vcs.revision", rev, "vcs.time", when, "vcs.modified", "false")),
			"jss v1.0.0 (7cae61c, 2026-12-31T12:00:00Z)"},
		{"dirty", info("v1.0.0", settings("vcs.revision", rev, "vcs.time", when, "vcs.modified", "true")),
			"jss v1.0.0 (7cae61c+dirty, 2026-12-31T12:00:00Z)"},
		{"dirty in version too", info("v1.0.1-0.20261231120000-7cae61c81ce8+dirty", settings("vcs.revision", rev, "vcs.time", when, "vcs.modified", "true")),
			"jss v1.0.1-0.20261231120000-7cae61c81ce8 (7cae61c+dirty, 2026-12-31T12:00:00Z)"},
		{"dirty in version only", info("v1.0.0+dirty", nil), "jss v1.0.0+dirty"},
		{"no vcs", info("(devel)", nil), "jss (devel)"},
		{"revision only", info("v1.0.0", settings("vcs.revision", rev)), "jss v1.0.0 (7cae61c)"},
		{"time only", info("v1.0.0", settings("vcs.time", when)), "jss v1.0.0 (2026-12-31T12:00:00Z)"},
		{"short revision", info("v1.0.0", settings("vcs.revision", "abc")), "jss v1.0.0 (abc)"},
		{"empty version", info("", nil), "jss (devel)"},
		{"no build info", nil, "jss (devel)"},
	} {
		if got := versionLine(tc.info); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
