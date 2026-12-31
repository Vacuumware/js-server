package main

import (
	"context"

	"github.com/Vacuumware/js-server/internal/export"
	"github.com/Vacuumware/js-server/internal/names"
	"github.com/Vacuumware/js-server/internal/store"
)

const exportUsage = `Usage:
  jss export [--after-id <n>] [--db <path>]

Writes submissions with id > n as JSONL to stdout, in ascending id order:
one {"id","site","module","origin","received_at","data"} object per line.
Control, line/paragraph separator, and format characters are written as
\uXXXX escapes. Remember the last id you processed and pass it next time.

Flags:
  --after-id <n>  decimal integer from 0 to 9223372036854775807 (default 0)
  --db <path>     SQLite database (default ./js-server.db)
`

func (a *app) export(ctx context.Context, args []string) error {
	pos, values, help, err := a.parseArgs(args, exportUsage, map[string]bool{"db": false, "after-id": false})
	if err != nil {
		return err
	}
	db, err := dbFlag(values, exportUsage)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return &usageError{msg: "export: takes no arguments", usage: exportUsage}
	}
	after, _ := values.get("after-id", "0")
	afterID, ok := names.AfterID(after)
	if !ok {
		return &usageError{msg: "export: --after-id must be a decimal integer from 0 to 9223372036854775807", usage: exportUsage}
	}
	if help {
		return a.showHelp(exportUsage)
	}
	st, err := store.Open(ctx, db)
	if err != nil {
		return err
	}
	defer st.Close()
	return export.Write(ctx, st, a.stdout, afterID)
}
