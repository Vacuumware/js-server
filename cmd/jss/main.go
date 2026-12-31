// Command jss is the js-server binary: `jss up` runs the server and the other
// commands read and write the SQLite database directly.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/Vacuumware/js-server/internal/names"
	"github.com/Vacuumware/js-server/internal/safetext"
)

const (
	exitOK      = 0
	exitRuntime = 1
	exitUsage   = 2
)

const defaultDB = "./js-server.db"

const topUsage = `jss — js-server: script switchboard and submission inbox for static sites

Usage:
  jss <command> [arguments] [flags]

Commands:
  up                                     run the server
  site add <name> [--origin <origin>]...  create a site
  site list                              list sites, origins, and enabled modules
  site origins <name> <origin>...        replace a site's origins
  module enable <site> <module>          switch a module on for a site
  module disable <site> <module>         switch a module off for a site
  reload                                 ask the running server to re-read --modules-dir
  export [--after-id <n>]                write submissions with id > n as JSONL to stdout
  status                                 print the status page data as plain text
  version                                print the jss version and build revision

Every command except version takes --db <path> (default ./js-server.db).
Run "jss <command> -h" for a command's arguments and flags.
`

// app holds the process streams and an optional test hook, so commands can
// run in-process from tests.
type app struct {
	stdout, stderr io.Writer
	// ready, if set, is called by `up` with the bound listener addresses.
	ready func(publicAddr, statusAddr string)
}

// usageError is a command-line mistake: exit 2 with a one-line message and
// short usage on stderr.
type usageError struct {
	msg   string
	usage string
}

func (e *usageError) Error() string { return e.msg }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := (&app{stdout: os.Stdout, stderr: os.Stderr}).run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

func (a *app) run(ctx context.Context, args []string) int {
	setPrivateUmask()
	if len(args) == 0 {
		return a.fail(&usageError{msg: "no command", usage: topUsage})
	}
	switch args[0] {
	case "-h", "--help":
		if len(args) > 1 {
			return a.fail(&usageError{msg: "help takes no other arguments or flags", usage: topUsage})
		}
		fmt.Fprint(a.stdout, topUsage)
		return exitOK
	case "up":
		return a.up(ctx, args[1:])
	case "site":
		return a.fail(a.site(ctx, args[1:]))
	case "module":
		return a.fail(a.module(ctx, args[1:]))
	case "reload":
		return a.fail(a.reload(ctx, args[1:]))
	case "export":
		return a.fail(a.export(ctx, args[1:]))
	case "status":
		return a.fail(a.status(ctx, args[1:]))
	case "version":
		return a.fail(a.version(args[1:]))
	}
	return a.fail(&usageError{msg: `unknown command "` + args[0] + `"`, usage: topUsage})
}

// fail maps an error to an exit code and prints it.
func (a *app) fail(err error) int {
	var ue *usageError
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, errHelpShown):
		return exitOK
	case errors.As(err, &ue):
		fmt.Fprintf(a.stderr, "jss: %s\n%s", safetext.Escape(ue.msg), shortUsage(ue.usage))
		return exitUsage
	default:
		fmt.Fprintf(a.stderr, "jss: %s\n", safetext.Escape(err.Error()))
		return exitRuntime
	}
}

// shortUsage is the "Usage:" block of a usage text, used after an error.
func shortUsage(usage string) string {
	_, rest, ok := strings.Cut(usage, "Usage:\n")
	if !ok {
		return usage
	}
	block, _, _ := strings.Cut(rest, "\n\n")
	return "usage:\n" + block + "\nRun with -h for help.\n"
}

var errHelpShown = errors.New("help shown")

// flagValues holds the values given for each flag name.
type flagValues map[string][]string

// get returns the flag's value and whether it was given, or def if not.
func (f flagValues) get(name, def string) (string, bool) {
	if v, ok := f[name]; ok {
		return v[0], true
	}
	return def, false
}

// parseArgs splits args into positional arguments and flag values by the
// accepted syntax (spec §2): flags as --flag <value> or --flag=<value>, each
// at most once unless flags[name] is true (repeatable), and -h/--help with no
// value, at most once. It reports whether help was asked for; the caller
// still validates every supplied value and argument before showing help, and
// skips only the checks for missing required ones.
func (a *app) parseArgs(args []string, usage string, flags map[string]bool) ([]string, flagValues, bool, error) {
	var positional []string
	values := flagValues{}
	help := false
	bad := func(format string, v ...any) ([]string, flagValues, bool, error) {
		return nil, nil, false, &usageError{msg: fmt.Sprintf(format, v...), usage: usage}
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			if help {
				return bad("flag -h/--help given more than once")
			}
			help = true
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
			continue
		}
		rest, long := strings.CutPrefix(arg, "--")
		name, value, hasValue := strings.Cut(rest, "=")
		repeatable, known := flags[name]
		if !long || !known {
			return bad(`unknown flag "%s"`, arg)
		}
		if !hasValue {
			if i+1 == len(args) {
				return bad("flag --%s needs a value", name)
			}
			i++
			value = args[i]
		}
		if _, seen := values[name]; seen && !repeatable {
			return bad("flag --%s given more than once", name)
		}
		values[name] = append(values[name], value)
	}
	return positional, values, help, nil
}

// showHelp prints a command's usage to stdout and returns errHelpShown.
func (a *app) showHelp(usage string) error {
	fmt.Fprint(a.stdout, usage)
	return errHelpShown
}

// pathRule describes the accepted --db and --modules-dir syntax.
const pathRule = "must be a non-empty path of printable ASCII"

// dbFlag returns the --db value, checked against the path rule.
func dbFlag(values flagValues, usage string) (string, error) {
	db, _ := values.get("db", defaultDB)
	if !names.Path(db) {
		return "", &usageError{msg: "--db " + pathRule, usage: usage}
	}
	return db, nil
}
