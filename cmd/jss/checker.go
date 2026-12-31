package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/Vacuumware/js-server/internal/modules"
	"github.com/Vacuumware/js-server/internal/public"
	"github.com/Vacuumware/js-server/internal/store"
)

// checkInterval is how often the change checker polls PRAGMA data_version.
const checkInterval = time.Second

// errModulesDirUnreadable is the fixed code recorded when a reload cannot
// read --modules-dir.
const errModulesDirUnreadable = "modules_dir_unreadable"

// switchboard keeps the public caches in step with the database and the
// module folder. Only its own goroutine touches it after startup.
type switchboard struct {
	st  *store.Store
	dir string
	log *slog.Logger
	pub *public.Handler
	now func() time.Time
	// load reads --modules-dir; nil means modules.Load.
	load   func(dir string) (modules.Result, error)
	loaded []modules.Module
	digest string
}

func (s *switchboard) loadDir() (modules.Result, error) {
	if s.load != nil {
		return s.load(s.dir)
	}
	return modules.Load(s.dir)
}

// startupLoad loads --modules-dir, failing if it is unreadable, and records
// the result, marking the reload requests made before the load as done.
// The counter is read first: a request made while the files are being read
// may describe an edit this load missed, so it is left for the checker.
func (s *switchboard) startupLoad(ctx context.Context) error {
	r, err := s.st.ReloadState(ctx)
	if err != nil {
		return err
	}
	res, err := s.loadDir()
	if err != nil {
		return err
	}
	return s.record(ctx, res, r.Requested)
}

// check reads one snapshot, runs a pending reload request, and rebuilds the
// caches from that snapshot.
func (s *switchboard) check(ctx context.Context) error {
	snap, err := s.st.Snapshot(ctx)
	if err != nil {
		return err
	}
	if r := snap.Reload; r.Requested > r.Done {
		if err := s.reload(ctx, r.Requested); err != nil {
			return err
		}
	}
	s.rebuild(snap.Sites)
	return nil
}

// reload re-reads --modules-dir for reload request n. If the folder cannot
// be read, the previous module set stays and the error code is recorded.
func (s *switchboard) reload(ctx context.Context, n int64) error {
	res, err := s.loadDir()
	if err != nil {
		s.log.Error("module reload failed", "error", errModulesDirUnreadable)
		return s.st.RecordLoadError(ctx, n, errModulesDirUnreadable)
	}
	return s.record(ctx, res, n)
}

// record stores a successful load and only then makes it the current set.
func (s *switchboard) record(ctx context.Context, res modules.Result, done int64) error {
	files := make([]store.ModuleFile, len(res.Files))
	for i, f := range res.Files {
		files[i] = store.ModuleFile{File: f.File, Status: f.Status, Bytes: f.Bytes, SHA256: f.SHA256}
	}
	if err := s.st.RecordLoad(ctx, files, done, s.now()); err != nil {
		return err
	}
	s.loaded = res.Modules
	skipped := 0
	for _, f := range res.Files {
		if f.Status != modules.StatusLoaded {
			skipped++
			s.log.Warn("module file skipped", "file", f.File, "reason", f.Status)
		}
	}
	s.log.Info("modules loaded", "loaded", len(res.Modules), "skipped", skipped)
	return nil
}

// rebuild swaps in new caches and logs when they changed. The server's own
// writes also trigger a rebuild; those produce identical caches.
func (s *switchboard) rebuild(sites []store.Site) {
	built := public.BuildSites(sites, s.loaded)
	s.pub.SetSites(built)
	if d := public.Digest(built); d != s.digest {
		s.digest = d
		s.log.Info("caches rebuilt", "sites", len(built))
	}
}

// run polls data_version every checkInterval until ctx ends. A failed check
// is logged, the last good caches keep serving, and it is retried on the
// next tick.
func (s *switchboard) run(ctx context.Context, w *store.Watcher) {
	t := time.NewTicker(checkInterval)
	defer t.Stop()
	retry := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		changed, err := w.Changed(ctx)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Error("change check failed", "err", err)
			}
			continue
		}
		if !changed && !retry {
			continue
		}
		if err := s.check(ctx); err != nil {
			if ctx.Err() == nil {
				s.log.Error("change check failed", "err", err)
			}
			retry = true
			continue
		}
		retry = false
	}
}
