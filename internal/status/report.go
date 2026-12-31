package status

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Vacuumware/js-server/internal/export"
	"github.com/Vacuumware/js-server/internal/modules"
	"github.com/Vacuumware/js-server/internal/safetext"
	"github.com/Vacuumware/js-server/internal/store"
)

// NewestLimit is how many of the newest submissions the status shows.
const NewestLimit = 50

// placeholderURL stands in for --public-url in embed tags when it is unset.
const placeholderURL = "https://PUBLIC-HOST"

// displayTime is how timestamps are shown, in the process's time zone.
const displayTime = "2 Jan 2006, 15:04 MST"

// Source is the database the status listener and `jss status` read.
type Source interface {
	export.Source
	Report(ctx context.Context, since time.Time, newest int) (store.Report, error)
	Path() string
}

// Runtime holds the facts only the running `up` process knows. `jss status`
// has none, so it passes nil.
type Runtime struct {
	StartedAt  time.Time
	ModulesDir string
	// PublicURL renders embed tags; empty means the placeholder.
	PublicURL string
	// Script returns the size and ETag of the script served for a site.
	Script func(site string) (size int, etag string, ok bool)
	// Now is the clock; nil means time.Now. Its location is the display
	// time zone.
	Now func() time.Time
}

// Page is the status data, shared by the status page and `jss status`.
// Every string from the database or the filesystem has already been passed
// through the safe-text rule; runtime-only fields are empty without a
// Runtime.
type Page struct {
	Runtime bool
	// LoadError is the fixed code of the last module load, or "".
	LoadError   string
	Warnings    []Warning
	UpSince     Time
	Database    string
	ModulesDir  string
	LastReload  Time
	Total       int64
	Counts      []Count
	Sites       []Site
	Loaded      []LoadedModule
	Missing     []MissingModule
	Skipped     []SkippedFile
	Submissions []Submission
}

// Time is a timestamp for display. Attr is the stored UTC value (for a
// <time datetime>) and Text the local time; both are empty for "never".
type Time struct {
	Attr, Text string
}

// Warning is one item of the Warnings section. Kind is "skipped",
// "missing", or "no_origins"; the other fields depend on it.
type Warning struct {
	Kind         string
	File, Reason string
	ReasonText   string
	Site, Module string
}

// Count is one site's submission counts.
type Count struct {
	Site         string
	Today, Total int64
}

// Site is one site card.
type Site struct {
	Name    string
	Origins []string
	Modules []ModuleState
	Script  string
	// Served, Size, ETag, and Embed are runtime-only.
	Served bool
	Size   string
	ETag   string
	Embed  string
}

// ModuleState is one module on a site card: "on", "off", or "missing".
type ModuleState struct {
	Name, State string
}

// LoadedModule is a module of the last successful load.
type LoadedModule struct {
	Name   string
	Bytes  string
	SHA256 string
}

// MissingModule is an enabled module that is not loaded.
type MissingModule struct {
	Name  string
	Sites []string
}

// SkippedFile is a file of --modules-dir that did not load.
type SkippedFile struct {
	File, Reason, ReasonText string
}

// Submission is one stored submission with its data as label/value rows.
type Submission struct {
	ID                   int64
	Site, Module, Origin string
	Time                 Time
	Fields               []Field
}

// Field is one top-level key of submission data. Empty marks an empty
// string, shown as a dash.
type Field struct {
	Key, Value string
	Empty      bool
}

// Attention reports whether the lamp shows its ring.
func (p *Page) Attention() bool { return len(p.Warnings) > 0 }

// LampLabel is the lamp's text label.
func (p *Page) LampLabel() string {
	label := "running"
	if p.LoadError != "" {
		label = "error"
	}
	if p.Attention() {
		label += ", needs attention"
	}
	return label
}

// Load reads the database and builds the page. now's location is the
// display time zone, and its local midnight starts "today".
func Load(ctx context.Context, src Source, rt *Runtime, now time.Time) (*Page, error) {
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	r, err := src.Report(ctx, midnight, NewestLimit)
	if err != nil {
		return nil, err
	}
	return Build(r, src.Path(), rt, now.Location())
}

// Build turns a database report into the page, applying the safe-text rule
// to every untrusted string and showing times in loc.
func Build(r store.Report, dbPath string, rt *Runtime, loc *time.Location) (*Page, error) {
	p := &Page{
		Runtime:    rt != nil,
		LoadError:  safetext.Escape(r.Reload.Error),
		Database:   safetext.Escape(dbPath),
		LastReload: showTime(r.Reload.LoadedAt, loc),
		Total:      r.Total,
	}
	if rt != nil {
		p.UpSince = showTime(rt.StartedAt.UTC().Format(store.TimeFormat), loc)
		p.ModulesDir = safetext.Escape(rt.ModulesDir)
	}

	loaded := map[string]bool{}
	var loadedNames []string
	for _, f := range r.Files {
		if f.Status == modules.StatusLoaded {
			name := strings.TrimSuffix(f.File, ".js")
			loaded[name] = true
			loadedNames = append(loadedNames, name)
			p.Loaded = append(p.Loaded, LoadedModule{
				Name: safetext.Escape(name), Bytes: thousands(f.Bytes), SHA256: safetext.Escape(short(f.SHA256)),
			})
			continue
		}
		s := SkippedFile{File: safetext.Escape(f.File), Reason: safetext.Escape(f.Status), ReasonText: reasonText(f.Status)}
		p.Skipped = append(p.Skipped, s)
		p.Warnings = append(p.Warnings, Warning{Kind: "skipped", File: s.File, Reason: s.Reason, ReasonText: s.ReasonText})
	}

	missingSites := map[string][]string{}
	var missingOrder []string
	var noOrigins []Warning
	for _, s := range r.Sites {
		site := buildSite(s, loaded, loadedNames, rt)
		p.Sites = append(p.Sites, site)
		c := r.Counts[s.Name]
		p.Counts = append(p.Counts, Count{Site: site.Name, Today: c.Today, Total: c.Total})
		for _, m := range s.Modules {
			if loaded[m] {
				continue
			}
			p.Warnings = append(p.Warnings, Warning{Kind: "missing", Site: site.Name, Module: safetext.Escape(m)})
			if _, seen := missingSites[m]; !seen {
				missingOrder = append(missingOrder, m)
			}
			missingSites[m] = append(missingSites[m], site.Name)
		}
		if len(s.Origins) == 0 {
			noOrigins = append(noOrigins, Warning{Kind: "no_origins", Site: site.Name})
		}
	}
	p.Warnings = append(p.Warnings, noOrigins...)
	for _, m := range missingOrder {
		p.Missing = append(p.Missing, MissingModule{Name: safetext.Escape(m), Sites: missingSites[m]})
	}

	for _, sub := range r.Newest {
		fields, err := dataFields(sub.Data)
		if err != nil {
			return nil, fmt.Errorf("submission %d: %w", sub.ID, err)
		}
		p.Submissions = append(p.Submissions, Submission{
			ID:     sub.ID,
			Site:   safetext.Escape(sub.Site),
			Module: safetext.Escape(sub.Module),
			Origin: safetext.Escape(sub.Origin),
			Time:   showTime(sub.ReceivedAt, loc),
			Fields: fields,
		})
	}
	return p, nil
}

// buildSite lists every loaded module as on or off, then each enabled
// module that is not loaded as missing.
func buildSite(s store.Site, loaded map[string]bool, loadedNames []string, rt *Runtime) Site {
	enabled := map[string]bool{}
	for _, m := range s.Modules {
		enabled[m] = true
	}
	name := safetext.Escape(s.Name)
	site := Site{Name: name, Script: "/s/" + name + ".js"}
	for _, o := range s.Origins {
		site.Origins = append(site.Origins, safetext.Escape(o))
	}
	for _, m := range loadedNames {
		state := "off"
		if enabled[m] {
			state = "on"
		}
		site.Modules = append(site.Modules, ModuleState{Name: safetext.Escape(m), State: state})
	}
	for _, m := range s.Modules {
		if !loaded[m] {
			site.Modules = append(site.Modules, ModuleState{Name: safetext.Escape(m), State: "missing"})
		}
	}
	if rt == nil {
		return site
	}
	base := rt.PublicURL
	if base == "" {
		base = placeholderURL
	}
	site.Embed = `<script src="` + base + site.Script + `" defer></script>`
	if rt.Script != nil {
		if size, etag, ok := rt.Script(s.Name); ok {
			site.Served = true
			site.Size = thousands(int64(size))
			site.ETag = short(strings.Trim(etag, `"`))
		}
	}
	return site
}

// showTime formats a stored UTC timestamp in loc. A value that does not
// parse (only possible by editing the database) is shown as stored.
func showTime(stored string, loc *time.Location) Time {
	if stored == "" {
		return Time{}
	}
	t, err := time.Parse(store.TimeFormat, stored)
	if err != nil {
		s := safetext.Escape(stored)
		return Time{Attr: s, Text: s}
	}
	return Time{Attr: stored, Text: t.In(loc).Format(displayTime)}
}

var errDataNotObject = errors.New("stored data is not a single JSON object")

// dataFields splits a stored data object into one field per top-level key,
// in stored order. Strings are text; other values are compact JSON. Keys and
// values at every nesting level follow the safe-text rule.
func dataFields(data string) ([]Field, error) {
	dec := json.NewDecoder(strings.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errDataNotObject
	}
	var fields []Field
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return nil, errDataNotObject
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, errDataNotObject
		}
		f := Field{Key: safetext.Escape(key)}
		if raw[0] == '"' {
			var s string
			if err := json.Unmarshal(raw, &s); err != nil {
				return nil, errDataNotObject
			}
			f.Value, f.Empty = safetext.Escape(s), s == ""
		} else {
			v, err := export.AppendValue(nil, string(raw))
			if err != nil {
				return nil, errDataNotObject
			}
			f.Value = string(v)
		}
		fields = append(fields, f)
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, errDataNotObject
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errDataNotObject
	}
	return fields, nil
}

var reasonTexts = map[string]string{
	modules.StatusBadName:    "invalid file name",
	modules.StatusNotRegular: "not a regular file",
	modules.StatusTooLarge:   "larger than 256 KiB",
	modules.StatusNotUTF8:    "not valid UTF-8",
	modules.StatusOutsideDir: "resolves outside the modules dir",
	modules.StatusReadError:  "could not be read",
}

// reasonText describes a skip reason; an unknown code has no description.
func reasonText(code string) string {
	return reasonTexts[code]
}

// short is the first 12 characters of a hex digest.
func short(hex string) string {
	if len(hex) > 12 {
		return hex[:12]
	}
	return hex
}

// thousands formats n with comma thousands separators, e.g. 4,562.
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}
