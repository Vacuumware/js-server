package status

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Vacuumware/js-server/internal/export"
	"github.com/Vacuumware/js-server/internal/store"
)

// fakeSource serves subs with id > afterID and then returns err. It records
// each call's afterID.
type fakeSource struct {
	subs   []store.Submission
	err    error
	calls  int
	afters []int64

	report    store.Report
	reportErr error
	since     time.Time
	newest    int
}

func (f *fakeSource) EachSubmission(_ context.Context, afterID int64, fn func(store.Submission) error) error {
	f.calls++
	f.afters = append(f.afters, afterID)
	for _, s := range f.subs {
		if s.ID > afterID {
			if err := fn(s); err != nil {
				return err
			}
		}
	}
	return f.err
}

// Report and Path make fakeSource a status Source. The report is the
// fake's report field; reportErr fails it.
func (f *fakeSource) Report(_ context.Context, since time.Time, newest int) (store.Report, error) {
	f.calls++
	f.since, f.newest = since, newest
	return f.report, f.reportErr
}

func (f *fakeSource) Path() string { return "/var/lib/js-server/js-server.db" }

func exportSubs() []store.Submission {
	return []store.Submission{
		{ID: 1, Site: "bakeries", Module: "popover", Origin: "https://bakeries.example",
			ReceivedAt: "2026-12-30T08:51:03.123Z", Data: `{"message":"hi"}`},
		{ID: 3, Site: "florists", Module: "popover", Origin: "https://florists.example",
			ReceivedAt: "2026-12-30T08:52:03.123Z", Data: "{\"k\u202e\":\"\\u001b\u2028\"}"},
	}
}

const exportHost = "127.0.0.1:8081"

func TestExport(t *testing.T) {
	src := &fakeSource{subs: exportSubs()}
	h := NewHandler([]string{exportHost}, src, nil, discard())
	for target, after := range map[string]int64{
		"/export.jsonl":                              0,
		"/export.jsonl?after_id=0":                   0,
		"/export.jsonl?after_id=1":                   1,
		"/export.jsonl?after_id=3":                   3,
		"/export.jsonl?after_id=9223372036854775807": 9223372036854775807,
		"/export.jsonl?other=x&after_id=1":           1,
	} {
		var want bytes.Buffer
		if err := export.Write(context.Background(), &fakeSource{subs: exportSubs()}, &want, after); err != nil {
			t.Fatal(err)
		}
		src.afters = nil
		rec := serve(h, http.MethodGet, target, exportHost)
		if rec.Code != http.StatusOK || rec.Body.String() != want.String() ||
			rec.Header().Get("Content-Type") != "application/jsonl; charset=utf-8" ||
			len(src.afters) != 1 || src.afters[0] != after {
			t.Errorf("GET %s = %d %q %v afters=%v; want body %q", target, rec.Code, rec.Body.String(), rec.Header(), src.afters, want.String())
		}
		checkCommonHeaders(t, target, rec)
	}
	body := serve(h, http.MethodGet, "/export.jsonl", exportHost).Body.String()
	if !strings.Contains(body, `{"k\u202e":"\u001b\u2028"}`) || strings.ContainsAny(body, "\x1b\u202e\u2028") {
		t.Errorf("export not in safe text: %q", body)
	}

	src.calls = 0
	rec := serve(h, http.MethodHead, "/export.jsonl?after_id=1", exportHost)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || src.calls != 0 ||
		rec.Header().Get("Content-Type") != "application/jsonl; charset=utf-8" {
		t.Errorf("HEAD = %d %q calls=%d %v", rec.Code, rec.Body.String(), src.calls, rec.Header())
	}
	checkCommonHeaders(t, "HEAD export", rec)
	if rec := serve(h, http.MethodHead, "/export.jsonl?after_id=-1", exportHost); rec.Code != http.StatusBadRequest {
		t.Errorf("HEAD bad after_id = %d, want 400", rec.Code)
	}
	if rec := serve(h, http.MethodGet, "/export.jsonl", "evil.example"); rec.Code != http.StatusForbidden || src.calls != 0 {
		t.Errorf("bad Host = %d calls=%d, want 403 and no store call", rec.Code, src.calls)
	}
}

func TestExportBadAfterID(t *testing.T) {
	src := &fakeSource{subs: exportSubs()}
	h := NewHandler([]string{exportHost}, src, nil, discard())
	for _, q := range []string{
		"after_id", "after_id=", "after_id=-1", "after_id=+1", "after_id=-0", "after_id=01", "after_id=00",
		"after_id=1.0", "after_id=1e3", "after_id=0x1", "after_id=abc", "after_id=9223372036854775808",
		"after_id=99999999999999999999", "after_id=%201", "after_id=1%20", "after_id=1+", "after_id=+",
		"after_id=%EF%BC%91", "after_id=%D9%A1", "after_id=1%00", "after_id=1%0a", "after_id=%E2%80%AE1",
		"after_id=1&after_id=2", "after_id=1&after_id=1", "after_id=1;x", "after_id=%zz", "x=%zz&after_id=1",
		"after_id=1,2",
	} {
		rec := serve(h, http.MethodGet, "/export.jsonl?"+q, exportHost)
		if rec.Code != http.StatusBadRequest || rec.Body.String() != "bad request\n" ||
			rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Errorf("?%s = %d %q %q, want 400", q, rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
		}
		checkCommonHeaders(t, "?"+q, rec)
	}
	if src.calls != 0 {
		t.Errorf("bad after_id reached the store %d times", src.calls)
	}
}

func TestExportPathIsExact(t *testing.T) {
	src := &fakeSource{subs: exportSubs()}
	h := NewHandler([]string{exportHost}, src, nil, discard())
	for _, p := range []string{"/export.jsonl/", "/EXPORT.jsonl", "/export.JSONL", "/export.json", "/export.jsonl.x",
		"/export", "//export.jsonl", "/./export.jsonl", "/x/../export.jsonl", "/export.jsonl/.."} {
		if rec := serve(h, http.MethodGet, p, exportHost); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", p, rec.Code)
		}
	}
	if src.calls != 0 {
		t.Errorf("other paths reached the store %d times", src.calls)
	}
}

func TestExportStoreErrorBeforeOutput(t *testing.T) {
	var logs bytes.Buffer
	src := &fakeSource{err: errors.New("SQL logic error: no such table: submissions (/var/lib/js-server.db)")}
	h := NewHandler([]string{exportHost}, src, nil, slog.New(slog.NewTextHandler(&logs, nil)))
	rec := serve(h, http.MethodGet, "/export.jsonl", exportHost)
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != "internal error\n" ||
		rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Errorf("store error = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	checkCommonHeaders(t, "500", rec)
	if !strings.Contains(logs.String(), "no such table") {
		t.Errorf("error not logged: %s", logs.String())
	}
}

// TestExportStoreErrorMidStream checks that a failure after output began
// aborts the response, so a consumer cannot mistake it for a complete
// export.
func TestExportStoreErrorMidStream(t *testing.T) {
	var subs []store.Submission
	for i := int64(1); i <= 200; i++ {
		subs = append(subs, store.Submission{ID: i, Site: "bakeries", Module: "popover", Origin: "https://bakeries.example",
			ReceivedAt: "2026-12-30T08:51:03.123Z", Data: `{"message":"` + strings.Repeat("x", 100) + `"}`})
	}
	src := &fakeSource{subs: subs, err: errors.New("disk I/O error")}
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = NewHandler([]string{srv.Listener.Addr().String()}, src, nil, discard())
	srv.Config.ErrorLog = slog.NewLogLogger(discard().Handler(), slog.LevelError)
	srv.Start()
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/export.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || err == nil || len(body) == 0 {
		t.Errorf("mid-stream error = %d, read err %v after %d bytes; want an aborted body", resp.StatusCode, err, len(body))
	}
}
