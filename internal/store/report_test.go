package store

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestReport(t *testing.T) {
	s, path := newDB(t)
	if got, _ := filepath.Abs(path); s.Path() != got {
		t.Errorf("Path() = %q, want %q", s.Path(), got)
	}
	if err := s.AddSite(ctx, "bakeries", []string{"https://bakeries.example"}, loadTime); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSite(ctx, "florists", nil, loadTime); err != nil {
		t.Fatal(err)
	}
	files := []ModuleFile{{File: "popover.js", Status: "loaded", Bytes: 3, SHA256: "abc"}, {File: "x.txt", Status: "bad_name"}}
	if err := s.RecordLoad(ctx, files, 0, loadTime); err != nil {
		t.Fatal(err)
	}
	since := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	// 51 bakeries submissions, the first one just before since; one for a
	// site name not (or no longer) in sites.
	for i := 0; i < 51; i++ {
		at := since.Add(time.Duration(i-1) * time.Millisecond)
		if err := s.InsertSubmission(ctx, "bakeries", "popover", "https://bakeries.example", []byte(`{"n":1}`), at); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.InsertSubmission(ctx, "printshops", "popover", "https://printshops.example", []byte(`{}`), since); err != nil {
		t.Fatal(err)
	}

	r, err := s.Report(ctx, since, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Sites) != 2 || r.Sites[0].Name != "bakeries" || r.Sites[1].Name != "florists" {
		t.Errorf("sites = %+v", r.Sites)
	}
	if !reflect.DeepEqual(r.Files, files) {
		t.Errorf("files = %+v", r.Files)
	}
	if r.Reload.LoadedAt != loadTime.Format(TimeFormat) {
		t.Errorf("reload = %+v", r.Reload)
	}
	want := map[string]SiteCount{"bakeries": {Today: 50, Total: 51}, "printshops": {Today: 1, Total: 1}}
	if !reflect.DeepEqual(r.Counts, want) || r.Total != 52 {
		t.Errorf("counts = %+v total %d", r.Counts, r.Total)
	}
	if len(r.Newest) != 50 || r.Newest[0].ID != 52 || r.Newest[49].ID != 3 {
		t.Fatalf("newest = %d rows, first %+v", len(r.Newest), r.Newest[0])
	}
	if sub := r.Newest[1]; sub.Site != "bakeries" || sub.Data != `{"n":1}` || sub.Origin != "https://bakeries.example" {
		t.Errorf("newest[1] = %+v", sub)
	}

	empty, _ := newDB(t)
	r, err = empty.Report(ctx, since, 50)
	if err != nil || r.Total != 0 || len(r.Counts) != 0 || r.Newest != nil || r.Sites != nil {
		t.Errorf("empty report = %+v, %v", r, err)
	}
}
