package store

import (
	"context"
	"database/sql"
	"time"
)

// ModuleFile is one row of module_files: the load result of one file in
// --modules-dir. Status is "loaded" or a skip reason.
type ModuleFile struct {
	File   string
	Status string
	Bytes  int64
	SHA256 string
}

// Reload is the module_reload row. LoadedAt and Error are empty when NULL.
type Reload struct {
	Requested, Done int64
	LoadedAt        string
	Error           string
}

// Snapshot is everything the server derives its caches from, read in one
// transaction.
type Snapshot struct {
	Sites  []Site
	Reload Reload
}

// EnableModule switches a module on for a site. The module must be in the
// server's last recorded loaded set. Enabling an enabled module is a no-op.
func (s *Store) EnableModule(ctx context.Context, site, module string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	exists, err := siteExists(ctx, tx, site)
	if err != nil {
		return err
	}
	if !exists {
		return ErrSiteNotFound
	}
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM module_files WHERE file = ? AND status = 'loaded'",
		module+".js").Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotLoaded
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO site_modules (site, module) VALUES (?, ?)", site, module); err != nil {
		return err
	}
	return tx.Commit()
}

// DisableModule switches a module off for a site, whether or not it is
// loaded. Disabling a disabled module is a no-op.
func (s *Store) DisableModule(ctx context.Context, site, module string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	exists, err := siteExists(ctx, tx, site)
	if err != nil {
		return err
	}
	if !exists {
		return ErrSiteNotFound
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM site_modules WHERE site = ? AND module = ?", site, module); err != nil {
		return err
	}
	return tx.Commit()
}

// RequestReload increments the reload request counter and returns its new
// value.
func (s *Store) RequestReload(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, "UPDATE module_reload SET requested = requested + 1 WHERE id = 1 RETURNING requested").Scan(&n)
	return n, err
}

func reloadRow(ctx context.Context, q querier) (Reload, error) {
	var r Reload
	var loadedAt, errCode sql.NullString
	err := q.QueryRowContext(ctx, "SELECT requested, done, loaded_at, error FROM module_reload WHERE id = 1").
		Scan(&r.Requested, &r.Done, &loadedAt, &errCode)
	r.LoadedAt, r.Error = loadedAt.String, errCode.String
	return r, err
}

// ReloadState returns the module_reload row.
func (s *Store) ReloadState(ctx context.Context) (Reload, error) {
	return reloadRow(ctx, s.db)
}

// ModuleFiles returns the result of the last successful load, by file name.
func (s *Store) ModuleFiles(ctx context.Context) ([]ModuleFile, error) {
	return moduleFiles(ctx, s.db)
}

type rowsQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func moduleFiles(ctx context.Context, q rowsQuerier) ([]ModuleFile, error) {
	rows, err := q.QueryContext(ctx, "SELECT file, status, bytes, sha256 FROM module_files ORDER BY file")
	if err != nil {
		return nil, err
	}
	var files []ModuleFile
	for rows.Next() {
		var f ModuleFile
		if err := rows.Scan(&f.File, &f.Status, &f.Bytes, &f.SHA256); err != nil {
			rows.Close()
			return nil, err
		}
		files = append(files, f)
	}
	return files, closeRows(rows)
}

// RecordLoad replaces module_files with a successful load and marks reload
// requests up to done as handled, in one transaction.
func (s *Store) RecordLoad(ctx context.Context, files []ModuleFile, done int64, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM module_files"); err != nil {
		return err
	}
	for _, f := range files {
		if _, err := tx.ExecContext(ctx, "INSERT INTO module_files (file, status, bytes, sha256) VALUES (?, ?, ?, ?)",
			f.File, f.Status, f.Bytes, f.SHA256); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE module_reload SET done = ?, loaded_at = ?, error = NULL WHERE id = 1",
		done, now.UTC().Format(TimeFormat)); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordLoadError marks reload requests up to done as handled with a fixed
// error code, keeping module_files and loaded_at.
func (s *Store) RecordLoadError(ctx context.Context, done int64, code string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE module_reload SET done = ?, error = ? WHERE id = 1", done, code)
	return err
}

// Snapshot reads sites, origins, switches, and the reload row in one read
// transaction.
func (s *Store) Snapshot(ctx context.Context) (Snapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()
	sites, err := sitesTx(ctx, tx)
	if err != nil {
		return Snapshot{}, err
	}
	reload, err := reloadRow(ctx, tx)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Sites: sites, Reload: reload}, nil
}

// InsertSubmission stores one submission; it is committed when it returns
// nil. data must be compact JSON.
func (s *Store) InsertSubmission(ctx context.Context, site, module, origin string, data []byte, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO submissions (site, module, origin, received_at, data) VALUES (?, ?, ?, ?, ?)",
		site, module, origin, now.UTC().Format(TimeFormat), string(data))
	return err
}

// Submission is one stored submission. Data is the compact JSON object as
// stored.
type Submission struct {
	ID         int64
	Site       string
	Module     string
	Origin     string
	ReceivedAt string
	Data       string
}

// EachSubmission calls fn for every submission with id > afterID in
// ascending id order, streaming from the database cursor. It stops at the
// first error from fn and returns it.
func (s *Store) EachSubmission(ctx context.Context, afterID int64, fn func(Submission) error) error {
	rows, err := s.db.QueryContext(ctx,
		"SELECT id, site, module, origin, received_at, data FROM submissions WHERE id > ? ORDER BY id", afterID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var sub Submission
		if err := rows.Scan(&sub.ID, &sub.Site, &sub.Module, &sub.Origin, &sub.ReceivedAt, &sub.Data); err != nil {
			rows.Close()
			return err
		}
		if err := fn(sub); err != nil {
			rows.Close()
			return err
		}
	}
	return closeRows(rows)
}

// Watcher reports database changes made by any other connection, including
// other processes, through PRAGMA data_version on one dedicated connection.
type Watcher struct {
	conn    *sql.Conn
	version int64
}

// NewWatcher opens the dedicated connection and records the current
// data_version as the baseline.
func (s *Store) NewWatcher(ctx context.Context) (*Watcher, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	w := &Watcher{conn: conn}
	if w.version, err = w.read(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	return w, nil
}

func (w *Watcher) read(ctx context.Context) (int64, error) {
	var v int64
	err := w.conn.QueryRowContext(ctx, "PRAGMA data_version").Scan(&v)
	return v, err
}

// Changed reports whether data_version moved since the last call.
func (w *Watcher) Changed(ctx context.Context) (bool, error) {
	v, err := w.read(ctx)
	if err != nil {
		return false, err
	}
	changed := v != w.version
	w.version = v
	return changed, nil
}

// Close releases the dedicated connection.
func (w *Watcher) Close() error {
	return w.conn.Close()
}
