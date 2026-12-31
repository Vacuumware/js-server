// Package modules loads module files from --modules-dir and assembles the
// per-site scripts served at /s/<site>.js (spec §6).
package modules

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Vacuumware/js-server/internal/names"
)

// MaxFileSize is the largest module file that loads.
const MaxFileSize = 256 << 10

// Load status values: StatusLoaded, or a skip reason.
const (
	StatusLoaded     = "loaded"
	StatusBadName    = "bad_name"
	StatusNotRegular = "not_regular"
	StatusTooLarge   = "too_large"
	StatusNotUTF8    = "not_utf8"
	StatusOutsideDir = "outside_dir"
	StatusReadError  = "read_error"
)

// ErrUnreadable means the folder itself is missing, not a directory, or
// cannot be listed.
var ErrUnreadable = errors.New("modules dir missing or unreadable")

// File is the load result for one directory entry, as stored in
// module_files. Bytes and SHA256 are zero for skipped files.
type File struct {
	File   string
	Status string
	Bytes  int64
	SHA256 string
}

// Module is a loaded module.
type Module struct {
	Name   string
	Source []byte
	SHA256 string
}

// Result is the outcome of one load: the loaded modules in ascending name
// order and one File per directory entry in ascending file name order.
type Result struct {
	Modules []Module
	Files   []File
}

// Load reads every entry directly inside dir through an os.Root, so ".."
// and symlinks resolving outside dir cannot be read. A bad entry is skipped
// with a reason; only a folder that cannot be opened or listed fails.
func Load(dir string) (Result, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Result{}, ErrUnreadable
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return Result{}, ErrUnreadable
	}
	entries, err := d.ReadDir(-1)
	d.Close()
	if err != nil {
		return Result{}, ErrUnreadable
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	var res Result
	for _, e := range entries {
		f, m := loadFile(root, e.Name())
		res.Files = append(res.Files, f)
		if m != nil {
			res.Modules = append(res.Modules, *m)
		}
	}
	return res, nil
}

// ModuleName returns the module name for a file name "<name>.js", or false
// if the file name does not follow the name rule.
func ModuleName(file string) (string, bool) {
	name, ok := strings.CutSuffix(file, ".js")
	return name, ok && names.Valid(name)
}

func loadFile(root *os.Root, file string) (File, *Module) {
	skip := func(status string) (File, *Module) { return File{File: file, Status: status}, nil }
	name, ok := ModuleName(file)
	if !ok {
		return skip(StatusBadName)
	}
	fi, err := root.Stat(file)
	if err != nil {
		return skip(statError(root, file, err))
	}
	if !fi.Mode().IsRegular() {
		return skip(StatusNotRegular)
	}
	if fi.Size() > MaxFileSize {
		return skip(StatusTooLarge)
	}
	src, err := readLimited(root, file)
	switch {
	case errors.Is(err, errTooLarge):
		return skip(StatusTooLarge)
	case err != nil:
		return skip(StatusReadError)
	case !utf8.Valid(src):
		return skip(StatusNotUTF8)
	}
	sum := sha256.Sum256(src)
	m := &Module{Name: name, Source: src, SHA256: hex.EncodeToString(sum[:])}
	return File{File: file, Status: StatusLoaded, Bytes: int64(len(src)), SHA256: m.SHA256}, m
}

// statError classifies a failed Stat. os.Root refuses symlinks that resolve
// outside the folder with an error that is neither "not exist" nor
// "permission".
func statError(root *os.Root, file string, err error) string {
	lfi, lerr := root.Lstat(file)
	if lerr == nil && lfi.Mode()&fs.ModeSymlink != 0 &&
		!errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrPermission) {
		return StatusOutsideDir
	}
	return StatusReadError
}

var errTooLarge = errors.New("module file too large")

// readLimited reads at most MaxFileSize bytes, so a file that grew after
// Stat still cannot exceed the limit.
func readLimited(root *os.Root, file string) ([]byte, error) {
	f, err := root.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	src, err := io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(src) > MaxFileSize {
		return nil, errTooLarge
	}
	return src, nil
}
