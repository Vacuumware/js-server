package main

import (
	"context"
	"time"

	"github.com/Vacuumware/js-server/internal/status"
	"github.com/Vacuumware/js-server/internal/store"
)

const statusUsage = `Usage:
  jss status [--db <path>]

Prints the status page data as plain text: warnings, overview, sites,
modules, and the 50 newest submissions. Times are in the local time zone
(set by TZ). Server status, up since, modules dir, script size, ETag, and
embed tags belong to the running server: see its status page.
Control, line/paragraph separator, and format characters are written as
\uXXXX escapes.

Flags:
  --db <path>  SQLite database (default ./js-server.db)
`

func (a *app) status(ctx context.Context, args []string) error {
	pos, values, help, err := a.parseArgs(args, statusUsage, map[string]bool{"db": false})
	if err != nil {
		return err
	}
	db, err := dbFlag(values, statusUsage)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return &usageError{msg: "status: takes no arguments", usage: statusUsage}
	}
	if help {
		return a.showHelp(statusUsage)
	}
	st, err := store.Open(ctx, db)
	if err != nil {
		return err
	}
	defer st.Close()
	page, err := status.Load(ctx, st, nil, time.Now())
	if err != nil {
		return err
	}
	return status.WriteText(a.stdout, page)
}
