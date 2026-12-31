package main

import (
	"fmt"
	"runtime/debug"
	"strings"

	"github.com/Vacuumware/js-server/internal/safetext"
)

const versionUsage = `Usage:
  jss version

Prints the jss version, VCS revision and commit time as recorded by Go at
build time. Takes no arguments and does not open the database.
`

const dirtyMarker = "+dirty"

func (a *app) version(args []string) error {
	pos, _, help, err := a.parseArgs(args, versionUsage, map[string]bool{})
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return &usageError{msg: "version: takes no arguments", usage: versionUsage}
	}
	if help {
		return a.showHelp(versionUsage)
	}
	info, _ := debug.ReadBuildInfo()
	fmt.Fprintln(a.stdout, safetext.Escape(versionLine(info)))
	return nil
}

// versionLine formats build info as `jss <version> (<revision>[+dirty], <time>)`,
// omitting whatever Go did not record.
func versionLine(info *debug.BuildInfo) string {
	version := "(devel)"
	var revision, vcsTime string
	dirty := false
	if info != nil {
		if info.Main.Version != "" {
			version = info.Main.Version
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				revision = s.Value
			case "vcs.time":
				vcsTime = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
	}
	// Go may already mark a dirty build in the version; show the marker once,
	// next to the revision when there is one.
	if v, ok := strings.CutSuffix(version, dirtyMarker); ok {
		version = v
		dirty = true
	}
	if len(revision) > 7 {
		revision = revision[:7]
	}
	if dirty {
		if revision != "" {
			revision += dirtyMarker
		} else {
			version += dirtyMarker
		}
	}
	line := "jss " + version
	var details []string
	for _, d := range []string{revision, vcsTime} {
		if d != "" {
			details = append(details, d)
		}
	}
	if len(details) > 0 {
		line += " (" + strings.Join(details, ", ") + ")"
	}
	return line
}
