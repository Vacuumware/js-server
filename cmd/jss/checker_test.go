package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Vacuumware/js-server/internal/modules"
	"github.com/Vacuumware/js-server/internal/public"
	"github.com/Vacuumware/js-server/internal/store"
)

// A reload requested while startup is reading the files may describe an
// edit that load missed, so startup must leave it for the checker.
func TestStartupLeavesConcurrentReloadPending(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, newDB(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "popover.js")
	if err := os.WriteFile(file, []byte("// old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	edited := []byte("// edited\n")

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sb := &switchboard{st: st, dir: dir, log: log, now: time.Now,
		pub: public.NewHandler(public.Config{Store: st, Log: log, Key: make([]byte, 32)})}
	sb.load = func(dir string) (modules.Result, error) {
		res, err := modules.Load(dir)
		// The operator edits the file and runs `jss reload` after the files
		// were read but before startup records the result.
		if err := os.WriteFile(file, edited, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := st.RequestReload(ctx); err != nil {
			t.Fatal(err)
		}
		sb.load = nil
		return res, err
	}

	if err := sb.startupLoad(ctx); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.ReloadState(ctx); r.Requested != 1 || r.Done != 0 {
		t.Fatalf("after startup reload = %+v, want request 1 still pending", r)
	}
	if err := sb.check(ctx); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.ReloadState(ctx); r.Done != 1 {
		t.Errorf("after check reload = %+v, want request 1 done", r)
	}
	sum := sha256.Sum256(edited)
	files, err := st.ModuleFiles(ctx)
	if err != nil || len(files) != 1 || files[0].SHA256 != hex.EncodeToString(sum[:]) {
		t.Errorf("module files = %+v, %v; want the edited content", files, err)
	}
}
