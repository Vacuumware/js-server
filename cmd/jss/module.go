package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Vacuumware/js-server/internal/modules"
	"github.com/Vacuumware/js-server/internal/names"
	"github.com/Vacuumware/js-server/internal/safetext"
	"github.com/Vacuumware/js-server/internal/store"
)

const moduleUsage = `Usage:
  jss module enable <site> <module> [--db <path>]
  jss module disable <site> <module> [--db <path>]

Run "jss module <subcommand> -h" for details.
`

const moduleEnableUsage = `Usage:
  jss module enable <site> <module> [--db <path>]

Switches a module on for a site. The module must be in the server's last
loaded set (see "jss reload"). The running server serves the new script
within about a second.

Flags:
  --db <path>  SQLite database (default ./js-server.db)
`

const moduleDisableUsage = `Usage:
  jss module disable <site> <module> [--db <path>]

Switches a module off for a site. The running server serves the new script
within about a second.

Flags:
  --db <path>  SQLite database (default ./js-server.db)
`

const reloadUsage = `Usage:
  jss reload [--db <path>]

Asks the running server to re-read --modules-dir, waits up to 5 s, and
prints each loaded module (name bytes sha256) and each skipped file with
its reason.

Flags:
  --db <path>  SQLite database (default ./js-server.db)
`

func (a *app) module(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return &usageError{msg: "module: missing subcommand", usage: moduleUsage}
	}
	switch args[0] {
	case "-h", "--help":
		if len(args) > 1 {
			return &usageError{msg: "module: help takes no other arguments or flags", usage: moduleUsage}
		}
		fmt.Fprint(a.stdout, moduleUsage)
		return nil
	case "enable":
		return a.moduleSwitch(ctx, args[1:], "enable", moduleEnableUsage)
	case "disable":
		return a.moduleSwitch(ctx, args[1:], "disable", moduleDisableUsage)
	}
	return &usageError{msg: fmt.Sprintf("module: unknown subcommand %q", args[0]), usage: moduleUsage}
}

func (a *app) moduleSwitch(ctx context.Context, args []string, verb, usage string) error {
	pos, values, help, err := a.parseArgs(args, usage, map[string]bool{"db": false})
	if err != nil {
		return err
	}
	db, err := dbFlag(values, usage)
	if err != nil {
		return err
	}
	bad := func(msg string) error { return &usageError{msg: "module " + verb + ": " + msg, usage: usage} }
	if len(pos) > 2 {
		return bad("expected a site name and a module name")
	}
	if len(pos) > 0 && !names.Valid(pos[0]) {
		return bad("invalid site name")
	}
	if len(pos) > 1 && !names.Valid(pos[1]) {
		return bad("invalid module name")
	}
	if help {
		return a.showHelp(usage)
	}
	if len(pos) != 2 {
		return bad("expected a site name and a module name")
	}
	st, err := store.Open(ctx, db)
	if err != nil {
		return err
	}
	defer st.Close()
	if verb == "enable" {
		return st.EnableModule(ctx, pos[0], pos[1])
	}
	return st.DisableModule(ctx, pos[0], pos[1])
}

// Reload polling: every reloadPoll for up to reloadWait.
const (
	reloadPoll = 200 * time.Millisecond
	reloadWait = 5 * time.Second
)

var errReloadNotPickedUp = errors.New("reload requested; is `jss up` running?")

func (a *app) reload(ctx context.Context, args []string) error {
	pos, values, help, err := a.parseArgs(args, reloadUsage, map[string]bool{"db": false})
	if err != nil {
		return err
	}
	db, err := dbFlag(values, reloadUsage)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return &usageError{msg: "reload: takes no arguments", usage: reloadUsage}
	}
	if help {
		return a.showHelp(reloadUsage)
	}
	st, err := store.Open(ctx, db)
	if err != nil {
		return err
	}
	defer st.Close()
	n, err := st.RequestReload(ctx)
	if err != nil {
		return err
	}
	r, err := waitReload(ctx, st, n)
	if err != nil {
		return err
	}
	if r.Error != "" {
		return fmt.Errorf("reload failed: %s", r.Error)
	}
	files, err := st.ModuleFiles(ctx)
	if err != nil {
		return err
	}
	a.printModuleFiles(files)
	return nil
}

// waitReload polls until the server marks request n done.
func waitReload(ctx context.Context, st *store.Store, n int64) (store.Reload, error) {
	deadline := time.Now().Add(reloadWait)
	for {
		r, err := st.ReloadState(ctx)
		if err != nil {
			return r, err
		}
		if r.Done >= n {
			return r, nil
		}
		if time.Now().After(deadline) {
			return r, errReloadNotPickedUp
		}
		select {
		case <-ctx.Done():
			return r, ctx.Err()
		case <-time.After(reloadPoll):
		}
	}
}

// printModuleFiles prints loaded modules as "name bytes sha256" and skipped
// files as "skipped file reason", with file names in safe text.
func (a *app) printModuleFiles(files []store.ModuleFile) {
	var b strings.Builder
	for _, f := range files {
		if name, ok := modules.ModuleName(f.File); ok && f.Status == modules.StatusLoaded {
			fmt.Fprintf(&b, "%s %d %s\n", name, f.Bytes, safetext.Escape(f.SHA256))
		}
	}
	for _, f := range files {
		if f.Status != modules.StatusLoaded {
			fmt.Fprintf(&b, "skipped %s %s\n", safetext.Escape(f.File), safetext.Escape(f.Status))
		}
	}
	fmt.Fprint(a.stdout, b.String())
}
