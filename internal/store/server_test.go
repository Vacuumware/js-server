package store

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

var loadTime = time.Date(2026, 12, 30, 8, 51, 3, 123_000_000, time.UTC)

func TestEnableDisableModule(t *testing.T) {
	s, _ := newDB(t)
	if err := s.AddSite(ctx, "bakeries", []string{"https://bakeries.example"}, loadTime); err != nil {
		t.Fatal(err)
	}
	if err := s.EnableModule(ctx, "bakeries", "popover"); !errors.Is(err, ErrNotLoaded) {
		t.Errorf("enable before any load = %v", err)
	}
	files := []ModuleFile{
		{File: "popover.js", Status: "loaded", Bytes: 3, SHA256: "abc"},
		{File: "banner.js", Status: "too_large"},
	}
	if err := s.RecordLoad(ctx, files, 0, loadTime); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		site, module string
		want         error
	}{
		{"bakeries", "popover", nil},
		{"bakeries", "popover", nil}, // already on: no-op
		{"bakeries", "banner", ErrNotLoaded},
		{"bakeries", "survey", ErrNotLoaded},
		{"florists", "popover", ErrSiteNotFound},
	} {
		if err := s.EnableModule(ctx, c.site, c.module); !errors.Is(err, c.want) {
			t.Errorf("enable %s/%s = %v, want %v", c.site, c.module, err, c.want)
		}
	}
	sites, _ := s.Sites(ctx)
	if !reflect.DeepEqual(sites[0].Modules, []string{"popover"}) {
		t.Errorf("modules = %v", sites[0].Modules)
	}
	if err := s.DisableModule(ctx, "florists", "popover"); !errors.Is(err, ErrSiteNotFound) {
		t.Errorf("disable on unknown site = %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := s.DisableModule(ctx, "bakeries", "popover"); err != nil {
			t.Errorf("disable #%d = %v", i+1, err)
		}
	}
	if sites, _ := s.Sites(ctx); len(sites[0].Modules) != 0 {
		t.Errorf("modules after disable = %v", sites[0].Modules)
	}
}

func TestReloadRow(t *testing.T) {
	s, _ := newDB(t)
	r, err := s.ReloadState(ctx)
	if err != nil || r != (Reload{}) {
		t.Fatalf("fresh reload row = %+v %v", r, err)
	}
	for want := int64(1); want <= 2; want++ {
		if n, err := s.RequestReload(ctx); err != nil || n != want {
			t.Errorf("RequestReload = %d %v, want %d", n, err, want)
		}
	}
	files := []ModuleFile{{File: "popover.js", Status: "loaded", Bytes: 3, SHA256: "abc"}, {File: "x.txt", Status: "bad_name"}}
	if err := s.RecordLoad(ctx, files, 2, loadTime); err != nil {
		t.Fatal(err)
	}
	r, _ = s.ReloadState(ctx)
	if r != (Reload{Requested: 2, Done: 2, LoadedAt: "2026-12-30T08:51:03.123Z"}) {
		t.Errorf("after load = %+v", r)
	}
	got, err := s.ModuleFiles(ctx)
	if err != nil || !reflect.DeepEqual(got, files) {
		t.Errorf("ModuleFiles = %+v %v", got, err)
	}

	s.RequestReload(ctx)
	if err := s.RecordLoadError(ctx, 3, "modules_dir_unreadable"); err != nil {
		t.Fatal(err)
	}
	r, _ = s.ReloadState(ctx)
	if r != (Reload{Requested: 3, Done: 3, LoadedAt: "2026-12-30T08:51:03.123Z", Error: "modules_dir_unreadable"}) {
		t.Errorf("after failed load = %+v", r)
	}
	if got, _ := s.ModuleFiles(ctx); !reflect.DeepEqual(got, files) {
		t.Errorf("failed load replaced module_files: %+v", got)
	}

	if err := s.RecordLoad(ctx, nil, 3, loadTime.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	r, _ = s.ReloadState(ctx)
	if r.Error != "" || r.LoadedAt != "2026-12-30T08:51:04.123Z" {
		t.Errorf("successful load did not clear the error: %+v", r)
	}
	if got, _ := s.ModuleFiles(ctx); len(got) != 0 {
		t.Errorf("module_files not replaced: %+v", got)
	}
}

func TestSnapshot(t *testing.T) {
	s, _ := newDB(t)
	s.AddSite(ctx, "printshops", []string{"https://printshops.example"}, loadTime)
	s.AddSite(ctx, "barbershops", nil, loadTime)
	s.RecordLoad(ctx, []ModuleFile{{File: "popover.js", Status: "loaded"}}, 0, loadTime)
	s.EnableModule(ctx, "printshops", "popover")
	s.RequestReload(ctx)
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := Snapshot{
		Sites: []Site{
			{Name: "barbershops"},
			{Name: "printshops", Origins: []string{"https://printshops.example"}, Modules: []string{"popover"}},
		},
		Reload: Reload{Requested: 1, Done: 0, LoadedAt: "2026-12-30T08:51:03.123Z"},
	}
	if !reflect.DeepEqual(snap, want) {
		t.Errorf("snapshot = %+v\nwant %+v", snap, want)
	}
}

func TestInsertSubmission(t *testing.T) {
	s, path := newDB(t)
	if err := s.InsertSubmission(ctx, "florists", "popover", "https://florists.example", []byte(`{"message":"hi"}`), loadTime); err != nil {
		t.Fatal(err)
	}
	var site, module, origin, at, data string
	if err := rawDB(t, path).QueryRow("SELECT site, module, origin, received_at, data FROM submissions WHERE id = 1").
		Scan(&site, &module, &origin, &at, &data); err != nil {
		t.Fatal(err)
	}
	if site != "florists" || module != "popover" || origin != "https://florists.example" ||
		at != "2026-12-30T08:51:03.123Z" || data != `{"message":"hi"}` {
		t.Errorf("row = %s %s %s %s %s", site, module, origin, at, data)
	}
}

// TestWatcherSeesOtherConnections checks that a commit through another
// Store (as the CLI process would make) moves data_version.
func TestWatcherSeesOtherConnections(t *testing.T) {
	s, path := newDB(t)
	w, err := s.NewWatcher(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if changed, err := w.Changed(ctx); err != nil || changed {
		t.Errorf("no change = %v %v", changed, err)
	}
	cli, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	if err := cli.AddSite(ctx, "bakeries", nil, loadTime); err != nil {
		t.Fatal(err)
	}
	if changed, err := w.Changed(ctx); err != nil || !changed {
		t.Errorf("after CLI commit = %v %v", changed, err)
	}
	if changed, _ := w.Changed(ctx); changed {
		t.Error("change reported twice")
	}
	if err := s.InsertSubmission(ctx, "bakeries", "popover", "https://bakeries.example", []byte(`{}`), loadTime); err != nil {
		t.Fatal(err)
	}
	if changed, _ := w.Changed(ctx); !changed {
		t.Error("commit on another pooled connection not seen")
	}
}
