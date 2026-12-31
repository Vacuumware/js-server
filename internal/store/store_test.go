package store

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"
)

var ctx = context.Background()

func TestMain(m *testing.M) {
	syscall.Umask(0o077) // as `jss` does at startup
	os.Exit(m.Run())
}

func newDB(t *testing.T) (*Store, string) {
	t.Helper()
	return newDBAt(t, filepath.Join(t.TempDir(), "js-server.db"))
}

func newDBAt(t *testing.T, path string) (*Store, string) {
	t.Helper()
	s, err := OpenOrCreate(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

// rawDB opens the file without the store's checks, as a test-only back door.
func rawDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestNewDatabaseIsPrivate(t *testing.T) {
	s, path := newDB(t)
	if err := s.AddSite(ctx, "bakeries", []string{"https://bakeries.example"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s mode = %v, want no group or other bits", filepath.Base(p), fi.Mode().Perm())
		}
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("database mode = %v, want 0600", fi.Mode().Perm())
	}
}

func TestPragmas(t *testing.T) {
	s, _ := newDB(t)
	checks := map[string]string{
		"journal_mode": "wal",
		"foreign_keys": "1",
		"busy_timeout": "5000",
		"synchronous":  "1", // NORMAL
		"user_version": "1",
	}
	for pragma, want := range checks {
		var got string
		if err := s.db.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("PRAGMA %s = %q, want %q", pragma, got, want)
		}
	}
}

func TestUnsafeModeRefused(t *testing.T) {
	s, path := newDB(t)
	s.Close()
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenOrCreate(ctx, path); !errors.Is(err, ErrUnsafeMode) {
		t.Errorf("OpenOrCreate on 0644: err = %v, want ErrUnsafeMode", err)
	}
	if _, err := Open(ctx, path); !errors.Is(err, ErrUnsafeMode) {
		t.Errorf("Open on 0644: err = %v, want ErrUnsafeMode", err)
	}
}

// TestModeCheckedOnOpenedPath covers "link/../file.db": the kernel follows
// the symlink before "..", but the path SQLite opens is cleaned lexically,
// so the two refer to different files. The mode must be checked on the file
// SQLite actually opens.
func TestModeCheckedOnOpenedPath(t *testing.T) {
	dir := t.TempDir()
	private := filepath.Join(dir, "private")
	if err := os.MkdirAll(filepath.Join(private, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, _ := newDBAt(t, filepath.Join(private, "bakeries.db"))
	s.Close()
	s, opened := newDBAt(t, filepath.Join(dir, "bakeries.db"))
	s.Close()
	if err := os.Chmod(opened, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(private, "sub"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	tricky := filepath.Join(dir, "link") + "/../bakeries.db"
	if _, err := Open(ctx, tricky); !errors.Is(err, ErrUnsafeMode) {
		t.Errorf("Open(%q): err = %v, want ErrUnsafeMode", tricky, err)
	}
	if _, err := OpenOrCreate(ctx, tricky); !errors.Is(err, ErrUnsafeMode) {
		t.Errorf("OpenOrCreate(%q): err = %v, want ErrUnsafeMode", tricky, err)
	}
}

func TestOpenMissingCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "js-server.db")
	if _, err := Open(ctx, path); !errors.Is(err, ErrNoDatabase) {
		t.Fatalf("err = %v, want ErrNoDatabase", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("Open created files: %v", entries)
	}
}

func TestOpenRefusesUnmigrated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "js-server.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, path); !errors.Is(err, ErrSchemaVersion) {
		t.Errorf("err = %v, want ErrSchemaVersion", err)
	}
}

func TestMigrationIsIdempotent(t *testing.T) {
	s, path := newDB(t)
	if err := s.AddSite(ctx, "florists", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s2, err := OpenOrCreate(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	sites, err := s2.Sites(ctx)
	if err != nil || len(sites) != 1 {
		t.Fatalf("sites = %v, %v", sites, err)
	}
	var n int
	if err := s2.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM module_reload WHERE id = 1").Scan(&n); err != nil || n != 1 {
		t.Errorf("module_reload rows = %d, %v; want 1", n, err)
	}
}

func TestHigherSchemaVersionRefused(t *testing.T) {
	s, path := newDB(t)
	s.Close()
	if _, err := rawDB(t, path).Exec("PRAGMA user_version = 2"); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenOrCreate(ctx, path); !errors.Is(err, ErrNewerSchema) {
		t.Errorf("OpenOrCreate: err = %v, want ErrNewerSchema", err)
	}
	if _, err := Open(ctx, path); !errors.Is(err, ErrSchemaVersion) {
		t.Errorf("Open: err = %v, want ErrSchemaVersion", err)
	}
}

func TestNotRegularRefused(t *testing.T) {
	dir := t.TempDir()
	if _, err := Open(ctx, dir); !errors.Is(err, ErrNotRegular) {
		t.Errorf("err = %v, want ErrNotRegular", err)
	}
}

func TestOpenOrCreateMissingDirFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing-dir", "js-server.db")
	if _, err := OpenOrCreate(ctx, path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v, want not-exist", err)
	}
}

func TestSites(t *testing.T) {
	s, path := newDB(t)
	now := time.Date(2026, 12, 30, 8, 51, 3, 123e6, time.FixedZone("SAST", 2*3600))
	if err := s.AddSite(ctx, "printshops", []string{"https://printshops.example", "https://a.printshops.example"}, now); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSite(ctx, "bakeries", nil, now); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSite(ctx, "bakeries", nil, now); !errors.Is(err, ErrSiteExists) {
		t.Errorf("duplicate AddSite: err = %v, want ErrSiteExists", err)
	}
	if _, err := rawDB(t, path).Exec("INSERT INTO site_modules (site, module) VALUES ('printshops', 'popover')"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Sites(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []Site{
		{Name: "bakeries"},
		{Name: "printshops", Origins: []string{"https://a.printshops.example", "https://printshops.example"}, Modules: []string{"popover"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Sites = %+v, want %+v", got, want)
	}
	var created string
	if err := s.db.QueryRowContext(ctx, "SELECT created_at FROM sites WHERE name = 'bakeries'").Scan(&created); err != nil {
		t.Fatal(err)
	}
	if created != "2026-12-30T06:51:03.123Z" {
		t.Errorf("created_at = %q", created)
	}

	if err := s.SetOrigins(ctx, "bakeries", []string{"https://bakeries.example"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetOrigins(ctx, "florists", []string{"https://florists.example"}); !errors.Is(err, ErrSiteNotFound) {
		t.Errorf("SetOrigins unknown site: err = %v, want ErrSiteNotFound", err)
	}
	got, _ = s.Sites(ctx)
	if !reflect.DeepEqual(got[0].Origins, []string{"https://bakeries.example"}) {
		t.Errorf("bakeries origins = %v", got[0].Origins)
	}
}

// failOrigin installs a test-only trigger that aborts any insert of origin.
func failOrigin(t *testing.T, path, origin string) {
	t.Helper()
	_, err := rawDB(t, path).Exec(`CREATE TRIGGER fail_origin BEFORE INSERT ON site_origins
		WHEN NEW.origin = '` + origin + `' BEGIN SELECT RAISE(ABORT, 'test abort'); END`)
	if err != nil {
		t.Fatal(err)
	}
}

func TestAddSiteIsAtomic(t *testing.T) {
	s, path := newDB(t)
	failOrigin(t, path, "https://fail.example")
	err := s.AddSite(ctx, "barbershops", []string{"https://barbershops.example", "https://fail.example"}, time.Now())
	if err == nil {
		t.Fatal("AddSite succeeded, want trigger abort")
	}
	var sites, origins int
	s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sites").Scan(&sites)
	s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_origins").Scan(&origins)
	if sites != 0 || origins != 0 {
		t.Errorf("after aborted AddSite: %d sites, %d origins; want 0, 0", sites, origins)
	}
}

func TestSetOriginsIsAtomic(t *testing.T) {
	s, path := newDB(t)
	old := []string{"https://barbershops.example"}
	if err := s.AddSite(ctx, "barbershops", old, time.Now()); err != nil {
		t.Fatal(err)
	}
	failOrigin(t, path, "https://fail.example")
	err := s.SetOrigins(ctx, "barbershops", []string{"https://new.example", "https://fail.example"})
	if err == nil {
		t.Fatal("SetOrigins succeeded, want trigger abort")
	}
	sites, _ := s.Sites(ctx)
	if !reflect.DeepEqual(sites[0].Origins, old) {
		t.Errorf("origins after aborted SetOrigins = %v, want %v", sites[0].Origins, old)
	}
}

func TestPing(t *testing.T) {
	s, _ := newDB(t)
	if err := s.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err := s.Ping(ctx); err == nil {
		t.Error("Ping on closed store succeeded")
	}
}
