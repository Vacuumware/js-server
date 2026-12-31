package status

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestDefaultHosts(t *testing.T) {
	h := NewHandler(DefaultHosts(8081), &fakeSource{}, nil, discard())
	for host, want := range map[string]int{
		"127.0.0.1:8081":  http.StatusOK,
		"LOCALHOST:8081":  http.StatusOK,
		"[::1]:8081":      http.StatusOK,
		"127.0.0.2:8081":  http.StatusForbidden,
		"127.0.0.1:8080":  http.StatusForbidden,
		"127.0.0.1":       http.StatusForbidden,
		"evil.example":    http.StatusForbidden,
		"":                http.StatusForbidden,
		"phone-host:8081": http.StatusForbidden,
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("Host %q = %d, want %d", host, rec.Code, want)
		}
	}
	listed := NewHandler([]string{"127.0.0.2:8081", "phone-host.tailnet.ts.net"}, &fakeSource{}, nil, discard())
	for _, host := range []string{"127.0.0.2:8081", "Phone-Host.tailnet.ts.net"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		listed.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("listed Host %q = %d, want 200", host, rec.Code)
		}
	}
}

func serve(h http.Handler, method, target, host string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func checkCommonHeaders(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	h := rec.Header()
	if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cross-Origin-Resource-Policy") != "same-origin" ||
		h.Get("Cache-Control") != "no-store" || h.Get("Set-Cookie") != "" {
		t.Errorf("%s: headers = %v", what, h)
	}
}

func TestRoutesMethodsAndHeaders(t *testing.T) {
	const host = "127.0.0.1:8081"
	src := &fakeSource{}
	h := NewHandler([]string{host}, src, nil, discard())
	notFound := []string{"/debug/pprof/", "/debug/vars", "/healthz", "/a/../b"}
	for _, p := range notFound {
		for _, m := range []string{http.MethodGet, http.MethodHead} {
			rec := serve(h, m, p, host)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s %s = %d, want 404", m, p, rec.Code)
			}
			checkCommonHeaders(t, m+" "+p, rec)
		}
	}
	// GET and HEAD on /, /style.css, and /export.jsonl are covered by the
	// page and export tests.
	for _, p := range append(notFound, "/", "/style.css", "/export.jsonl", "/export.jsonl?after_id=1", "/export.jsonl?after_id=x") {
		for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions, "TRACE"} {
			rec := serve(h, m, p, host)
			if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" ||
				rec.Body.String() != "method not allowed\n" {
				t.Errorf("%s %s = %d Allow=%q %q", m, p, rec.Code, rec.Header().Get("Allow"), rec.Body.String())
			}
			checkCommonHeaders(t, m+" "+p, rec)
		}
	}
	if src.calls != 0 {
		t.Errorf("rejected methods reached the store %d times", src.calls)
	}
	rec := serve(h, http.MethodPost, "/", "evil.example")
	if rec.Code != http.StatusForbidden || rec.Body.String() != "forbidden\n" {
		t.Errorf("bad Host = %d %q, want 403 forbidden", rec.Code, rec.Body.String())
	}
	checkCommonHeaders(t, "403", rec)
	rec = serve(h, http.MethodGet, "/nope", host)
	if rec.Body.String() != "not found\n" || rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Errorf("404 = %q %q", rec.Body.String(), rec.Header().Get("Content-Type"))
	}
}

func TestPanicGivesFixedBody(t *testing.T) {
	const host = "127.0.0.1:8081"
	h := wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom: SELECT secret FROM /var/lib/js-server.db")
	}), []string{host}, discard())
	rec := serve(h, http.MethodGet, "/", host)
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != "internal error\n" {
		t.Errorf("panic = %d %q", rec.Code, rec.Body.String())
	}
	checkCommonHeaders(t, "500", rec)
}

func TestServerSettings(t *testing.T) {
	s := NewServer(http.NotFoundHandler(), discard())
	if s.ReadHeaderTimeout != 5*time.Second || s.ReadTimeout != 10*time.Second ||
		s.WriteTimeout != 120*time.Second || s.IdleTimeout != 60*time.Second || s.MaxHeaderBytes != 16<<10 ||
		!s.DisableGeneralOptionsHandler {
		t.Errorf("server settings = %+v", s)
	}
}
