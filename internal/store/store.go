// Package store owns the SQLite database: opening it safely, the schema, and
// the read and write functions shared by the CLI and the server.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// SchemaVersion is the PRAGMA user_version this build reads and writes.
const SchemaVersion = 1

// TimeFormat is how timestamps are stored: UTC RFC 3339 with milliseconds.
const TimeFormat = "2006-01-02T15:04:05.000Z"

var (
	ErrNoDatabase    = errors.New("database not found; run `jss up` first")
	ErrSchemaVersion = errors.New("unsupported database schema version; run `jss up` first")
	ErrNewerSchema   = errors.New("database schema is newer than this jss")
	ErrUnsafeMode    = errors.New("database file grants group or other permissions; chmod 600 it")
	ErrNotRegular    = errors.New("database path is not a regular file")
	ErrSiteExists    = errors.New("site already exists")
	ErrSiteNotFound  = errors.New("site not found")
	ErrNotLoaded     = errors.New("module is not in the server's last loaded set; add the file and run `jss reload`")
)

const schema = `
CREATE TABLE sites (name TEXT PRIMARY KEY, created_at TEXT NOT NULL);
CREATE TABLE site_origins (
  site TEXT NOT NULL REFERENCES sites(name), origin TEXT NOT NULL,
  PRIMARY KEY (site, origin));
CREATE TABLE site_modules (
  site TEXT NOT NULL REFERENCES sites(name), module TEXT NOT NULL,
  PRIMARY KEY (site, module));
CREATE TABLE submissions (
  id INTEGER PRIMARY KEY, site TEXT NOT NULL, module TEXT NOT NULL,
  origin TEXT NOT NULL, received_at TEXT NOT NULL,
  data TEXT NOT NULL);
CREATE TABLE module_reload (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  requested INTEGER NOT NULL DEFAULT 0, done INTEGER NOT NULL DEFAULT 0,
  loaded_at TEXT, error TEXT);
CREATE TABLE module_files (
  file TEXT PRIMARY KEY, status TEXT NOT NULL,
  bytes INTEGER NOT NULL, sha256 TEXT NOT NULL);
INSERT INTO module_reload (id) VALUES (1);
`

// Store is an open database.
type Store struct {
	db   *sql.DB
	path string
}

// OpenOrCreate is used by `jss up`: it creates a missing database file with
// mode 0600, refuses an unsafe file mode, and applies the schema to a new
// database. It refuses a schema version newer than SchemaVersion.
func OpenOrCreate(ctx context.Context, path string) (*Store, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	switch {
	case err == nil:
		if err := f.Close(); err != nil {
			return nil, err
		}
	case !errors.Is(err, fs.ErrExist):
		return nil, err
	}
	s, err := open(path)
	if err != nil {
		return nil, err
	}
	if err := s.migrate(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Open is used by every command except `up`. It never creates or migrates
// the database and requires the current schema version.
func Open(ctx context.Context, path string) (*Store, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	s, err := open(path)
	if err != nil {
		return nil, err
	}
	v, err := s.userVersion(ctx, s.db)
	if err == nil && v != SchemaVersion {
		err = ErrSchemaVersion
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// open checks the file mode and opens an existing file; SQLite's mode=rw
// makes sure a file removed in between is not recreated. absPath must be the
// exact path SQLite opens: filepath.Abs cleans ".." lexically, so checking
// the caller's original path could inspect a different file through a
// symlink.
func open(absPath string) (*Store, error) {
	if err := checkFile(absPath); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn(absPath))
	if err != nil {
		return nil, err
	}
	return &Store{db: db, path: absPath}, nil
}

// Path returns the absolute path of the database file.
func (s *Store) Path() string {
	return s.path
}

func checkFile(path string) error {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNoDatabase
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return ErrNotRegular
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return ErrUnsafeMode
	}
	return nil
}

// dsn builds a SQLite URI for an absolute path with the per-connection pragmas.
func dsn(absPath string) string {
	escaped := strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(filepath.ToSlash(absPath))
	return "file:" + escaped + "?mode=rw&_txlock=immediate" +
		"&_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=foreign_keys(1)" +
		"&_pragma=synchronous(NORMAL)"
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) userVersion(ctx context.Context, q querier) (int, error) {
	var v int
	err := q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v)
	return v, err
}

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v, err := s.userVersion(ctx, tx)
	if err != nil {
		return err
	}
	switch {
	case v == SchemaVersion:
		return nil
	case v != 0:
		return ErrNewerSchema
	}
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

// Close closes the database.
func (s *Store) Close() error {
	return s.db.Close()
}

// Ping checks that the database answers a query.
func (s *Store) Ping(ctx context.Context) error {
	var one int
	return s.db.QueryRowContext(ctx, "SELECT 1").Scan(&one)
}

// Site is a site with its origins and enabled modules, each sorted.
type Site struct {
	Name    string
	Origins []string
	Modules []string
}

// AddSite inserts a site and its origins in one transaction. Name and
// origins must already be validated.
func (s *Store) AddSite(ctx context.Context, name string, origins []string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	exists, err := siteExists(ctx, tx, name)
	if err != nil {
		return err
	}
	if exists {
		return ErrSiteExists
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO sites (name, created_at) VALUES (?, ?)",
		name, now.UTC().Format(TimeFormat)); err != nil {
		return err
	}
	if err := insertOrigins(ctx, tx, name, origins); err != nil {
		return err
	}
	return tx.Commit()
}

// SetOrigins replaces a site's origins in one transaction. Origins must
// already be validated.
func (s *Store) SetOrigins(ctx context.Context, name string, origins []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	exists, err := siteExists(ctx, tx, name)
	if err != nil {
		return err
	}
	if !exists {
		return ErrSiteNotFound
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM site_origins WHERE site = ?", name); err != nil {
		return err
	}
	if err := insertOrigins(ctx, tx, name, origins); err != nil {
		return err
	}
	return tx.Commit()
}

func siteExists(ctx context.Context, tx *sql.Tx, name string) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM sites WHERE name = ?", name).Scan(&n)
	return n > 0, err
}

func insertOrigins(ctx context.Context, tx *sql.Tx, site string, origins []string) error {
	for _, o := range origins {
		if _, err := tx.ExecContext(ctx, "INSERT INTO site_origins (site, origin) VALUES (?, ?)", site, o); err != nil {
			return err
		}
	}
	return nil
}

// Sites returns all sites ordered by name, read in one transaction.
func (s *Store) Sites(ctx context.Context) ([]Site, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return sitesTx(ctx, tx)
}

func sitesTx(ctx context.Context, tx *sql.Tx) ([]Site, error) {
	var sites []Site
	index := map[string]int{}
	rows, err := tx.QueryContext(ctx, "SELECT name FROM sites ORDER BY name")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		index[name] = len(sites)
		sites = append(sites, Site{Name: name})
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}

	err = eachPair(ctx, tx, "SELECT site, origin FROM site_origins ORDER BY site, origin", func(site, origin string) {
		if i, ok := index[site]; ok {
			sites[i].Origins = append(sites[i].Origins, origin)
		}
	})
	if err != nil {
		return nil, err
	}
	err = eachPair(ctx, tx, "SELECT site, module FROM site_modules ORDER BY site, module", func(site, module string) {
		if i, ok := index[site]; ok {
			sites[i].Modules = append(sites[i].Modules, module)
		}
	})
	if err != nil {
		return nil, err
	}
	return sites, nil
}

func eachPair(ctx context.Context, tx *sql.Tx, query string, fn func(a, b string)) error {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			rows.Close()
			return err
		}
		fn(a, b)
	}
	return closeRows(rows)
}

func closeRows(rows *sql.Rows) error {
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	return rows.Close()
}
