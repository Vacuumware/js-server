package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Vacuumware/js-server/internal/names"
	"github.com/Vacuumware/js-server/internal/safetext"
	"github.com/Vacuumware/js-server/internal/store"
)

const siteUsage = `Usage:
  jss site add <name> [--origin <origin>]... [--db <path>]
  jss site list [--db <path>]
  jss site origins <name> <origin>... [--db <path>]

Run "jss site <subcommand> -h" for details.
`

const siteAddUsage = `Usage:
  jss site add <name> [--origin <origin>]... [--db <path>]

Creates a site with zero or more origins, in one transaction.
<name> matches ^[a-z0-9][a-z0-9-]{0,31}$. An origin is http://<host>[:<port>]
or https://<host>[:<port>], exactly as the browser sends it (lowercase, no
default port, no trailing slash); at most 20 per site, no repeats.

Flags:
  --origin <origin>  allowed origin (repeatable)
  --db <path>        SQLite database (default ./js-server.db)
`

const siteListUsage = `Usage:
  jss site list [--db <path>]

Prints one line per site: name<TAB>origins<TAB>enabled modules.

Flags:
  --db <path>  SQLite database (default ./js-server.db)
`

const siteOriginsUsage = `Usage:
  jss site origins <name> <origin>... [--db <path>]

Replaces the site's origins, in one transaction. At least one origin is required.

Flags:
  --db <path>  SQLite database (default ./js-server.db)
`

func (a *app) site(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return &usageError{msg: "site: missing subcommand", usage: siteUsage}
	}
	switch args[0] {
	case "-h", "--help":
		if len(args) > 1 {
			return &usageError{msg: "site: help takes no other arguments or flags", usage: siteUsage}
		}
		fmt.Fprint(a.stdout, siteUsage)
		return nil
	case "add":
		return a.siteAdd(ctx, args[1:])
	case "list":
		return a.siteList(ctx, args[1:])
	case "origins":
		return a.siteOrigins(ctx, args[1:])
	}
	return &usageError{msg: fmt.Sprintf("site: unknown subcommand %q", args[0]), usage: siteUsage}
}

func (a *app) siteAdd(ctx context.Context, args []string) error {
	pos, values, help, err := a.parseArgs(args, siteAddUsage, map[string]bool{"db": false, "origin": true})
	if err != nil {
		return err
	}
	db, err := dbFlag(values, siteAddUsage)
	if err != nil {
		return err
	}
	if len(pos) > 1 || (len(pos) == 0 && !help) {
		return &usageError{msg: "site add: expected exactly one site name", usage: siteAddUsage}
	}
	if len(pos) == 1 && !names.Valid(pos[0]) {
		return &usageError{msg: "site add: invalid site name", usage: siteAddUsage}
	}
	origins := values["origin"]
	if err := checkOrigins(origins, siteAddUsage); err != nil {
		return err
	}
	if help {
		return a.showHelp(siteAddUsage)
	}
	name := pos[0]
	st, err := store.Open(ctx, db)
	if err != nil {
		return err
	}
	defer st.Close()
	return st.AddSite(ctx, name, origins, time.Now())
}

func (a *app) siteOrigins(ctx context.Context, args []string) error {
	pos, values, help, err := a.parseArgs(args, siteOriginsUsage, map[string]bool{"db": false})
	if err != nil {
		return err
	}
	db, err := dbFlag(values, siteOriginsUsage)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		if !names.Valid(pos[0]) {
			return &usageError{msg: "site origins: invalid site name", usage: siteOriginsUsage}
		}
		if err := checkOrigins(pos[1:], siteOriginsUsage); err != nil {
			return err
		}
	}
	if help {
		return a.showHelp(siteOriginsUsage)
	}
	if len(pos) < 2 {
		return &usageError{msg: "site origins: expected a site name and at least one origin", usage: siteOriginsUsage}
	}
	name, origins := pos[0], pos[1:]
	st, err := store.Open(ctx, db)
	if err != nil {
		return err
	}
	defer st.Close()
	return st.SetOrigins(ctx, name, origins)
}

func (a *app) siteList(ctx context.Context, args []string) error {
	pos, values, help, err := a.parseArgs(args, siteListUsage, map[string]bool{"db": false})
	if err != nil {
		return err
	}
	db, err := dbFlag(values, siteListUsage)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return &usageError{msg: "site list: takes no arguments", usage: siteListUsage}
	}
	if help {
		return a.showHelp(siteListUsage)
	}
	st, err := store.Open(ctx, db)
	if err != nil {
		return err
	}
	defer st.Close()
	sites, err := st.Sites(ctx)
	if err != nil {
		return err
	}
	for _, s := range sites {
		fmt.Fprintf(a.stdout, "%s\t%s\t%s\n", safetext.Escape(s.Name), safeJoin(s.Origins), safeJoin(s.Modules))
	}
	return nil
}

// checkOrigins applies the origin rule, the per-site limit, and the no-repeat
// rule. The error message never echoes the input, which may hold control
// characters.
func checkOrigins(origins []string, usage string) error {
	seen := map[string]bool{}
	for i, o := range origins {
		if !names.Origin(o) {
			return &usageError{msg: fmt.Sprintf("invalid origin #%d (want http://<host>[:<port>] or https://<host>[:<port>], no default port)", i+1), usage: usage}
		}
		if seen[o] {
			return &usageError{msg: fmt.Sprintf("origin #%d repeats an earlier one", i+1), usage: usage}
		}
		seen[o] = true
	}
	if len(origins) > names.MaxOrigins {
		return &usageError{msg: fmt.Sprintf("at most %d origins per site", names.MaxOrigins), usage: usage}
	}
	return nil
}

// safeJoin applies the safe-text rule to each value and joins them with commas.
func safeJoin(values []string) string {
	escaped := make([]string, len(values))
	for i, v := range values {
		escaped[i] = safetext.Escape(v)
	}
	return strings.Join(escaped, ",")
}
