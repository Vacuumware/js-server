package public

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
)

type fakeDB struct{ err error }

func (f fakeDB) Ping(context.Context) error { return f.err }

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func do(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestNotFoundEverywhereElse(t *testing.T) {
	h := NewHandler(fakeDB{}, discard())
	paths := []string{
		"/", "/style.css", "/export.jsonl", "/export.jsonl?after_id=0",
		"/debug/pprof/", "/debug/pprof/heap", "/debug/vars",
		"/s/bakeries.js", "/t/bakeries", "/in/bakeries/popover",
		"/healthz/", "/a/../healthz", "//healthz", "/s/../x.js",
		"/in/blog/..%2f..%2fetc%2fpasswd",
	}
	for _, p := range paths {
		for _, m := range []string{http.MethodGet, http.MethodPost} {
			rec := do(h, m, p)
			if rec.Code != http.StatusNotFound || rec.Body.String() != `{"error":"not_found"}` {
				t.Errorf("%s %s = %d %q, want 404 not_found", m, p, rec.Code, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("%s %s Content-Type = %q", m, p, ct)
			}
			if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("%s %s missing nosniff", m, p)
			}
		}
	}
}

func TestHealthz(t *testing.T) {
	cases := []struct {
		db   fakeDB
		code int
		body string
	}{
		{fakeDB{}, http.StatusOK, "ok"},
		{fakeDB{errors.New("SQL logic error: no such table: secret_path")}, http.StatusServiceUnavailable, "unavailable"},
	}
	for _, c := range cases {
		rec := do(NewHandler(c.db, discard()), http.MethodGet, "/healthz")
		if rec.Code != c.code || rec.Body.String() != c.body {
			t.Errorf("healthz = %d %q, want %d %q", rec.Code, rec.Body.String(), c.code, c.body)
		}
		h := rec.Header()
		if h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Content-Type") != "text/plain; charset=utf-8" || h.Get("Set-Cookie") != "" {
			t.Errorf("healthz headers = %v", h)
		}
	}
	rec := do(NewHandler(fakeDB{}, discard()), http.MethodPost, "/healthz")
	if rec.Code != http.StatusMethodNotAllowed || rec.Body.String() != `{"error":"method_not_allowed"}` {
		t.Errorf("POST /healthz = %d %q", rec.Code, rec.Body.String())
	}
}

func TestPanicGivesFixedBody(t *testing.T) {
	var logs bytes.Buffer
	h := wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		panic("boom at /var/lib/js-server/secret.db")
	}), slog.New(slog.NewTextHandler(&logs, nil)))
	rec := do(h, http.MethodGet, "/x")
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != `{"error":"internal"}` {
		t.Errorf("panic = %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("panic headers = %v", rec.Header())
	}
	if !strings.Contains(logs.String(), "boom") {
		t.Error("panic was not logged")
	}
}

func TestServerSettings(t *testing.T) {
	s := NewServer(http.NotFoundHandler(), discard())
	if s.ReadHeaderTimeout != 5*time.Second || s.ReadTimeout != 10*time.Second ||
		s.WriteTimeout != 15*time.Second || s.IdleTimeout != 60*time.Second || s.MaxHeaderBytes != 16<<10 ||
		!s.DisableGeneralOptionsHandler {
		t.Errorf("server settings = %+v", s)
	}
}
