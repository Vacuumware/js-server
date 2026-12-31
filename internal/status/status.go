// Package status is the loopback-only, read-only status listener: Host
// checks, its routes, error format, and http.Server settings.
package status

import (
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Vacuumware/js-server/internal/export"
	"github.com/Vacuumware/js-server/internal/httpx"
	"github.com/Vacuumware/js-server/internal/names"
)

// DefaultHosts returns the Host values accepted when --status-hosts is not set.
func DefaultHosts(port uint16) []string {
	p := strconv.Itoa(int(port))
	return []string{"127.0.0.1:" + p, "localhost:" + p, "[::1]:" + p}
}

// NewServer returns the status http.Server with the spec §4 limits. Its
// WriteTimeout is longer than the public one to leave room for exports.
func NewServer(h http.Handler, errLog *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		// Without this, net/http answers "OPTIONS *" itself with 200,
		// bypassing the Host and method checks and the common headers.
		DisableGeneralOptionsHandler: true,
		ErrorLog:                     slog.NewLogLogger(errLog.Handler(), slog.LevelWarn),
	}
}

// NewHandler returns the status handler. hosts are the accepted Host header
// values, compared case-insensitively; src is the database; rt holds the
// running process's facts shown on the page.
func NewHandler(hosts []string, src Source, rt *Runtime, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		servePage(w, r, src, rt, log)
	})
	mux.HandleFunc("/style.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Write(styleCSS)
	})
	mux.HandleFunc("/export.jsonl", func(w http.ResponseWriter, r *http.Request) {
		serveExport(w, r, src, log)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound)
	})
	return wrap(mux, hosts, log)
}

// serveExport streams the JSONL export. If it fails before any byte reached
// the client the answer is a plain 500; after that the status line is
// already sent, so the connection is aborted and the client sees a
// truncated response instead of a clean end.
func serveExport(w http.ResponseWriter, r *http.Request, src export.Source, log *slog.Logger) {
	afterID, ok := afterIDParam(r.URL.RawQuery)
	if !ok {
		writeError(w, http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/jsonl; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	cw := &countingWriter{w: w}
	if err := export.Write(r.Context(), src, cw, afterID); err != nil {
		log.Error("export failed", "err", err)
		if cw.n == 0 {
			writeError(w, http.StatusInternalServerError)
			return
		}
		panic(http.ErrAbortHandler)
	}
}

// afterIDParam returns the after_id query value (default 0). A query that
// does not parse, a repeated after_id, or a value outside the accepted
// syntax is invalid.
func afterIDParam(rawQuery string) (int64, bool) {
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return 0, false
	}
	v, ok := q["after_id"]
	if !ok {
		return 0, true
	}
	if len(v) != 1 {
		return 0, false
	}
	return names.AfterID(v[0])
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// wrap applies, in order: common headers, panic recovery, the Host
// allowlist, the GET/HEAD method check, and the clean-path check.
func wrap(next http.Handler, hosts []string, log *slog.Logger) http.Handler {
	allowed := make(map[string]bool, len(hosts))
	for _, h := range hosts {
		allowed[strings.ToLower(h)] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				log.Error("status handler panic", "panic", v)
				writeError(w, http.StatusInternalServerError)
			}
		}()
		switch {
		case !allowed[strings.ToLower(r.Host)]:
			writeError(w, http.StatusForbidden)
		case r.Method != http.MethodGet && r.Method != http.MethodHead:
			h.Set("Allow", "GET, HEAD")
			writeError(w, http.StatusMethodNotAllowed)
		case !httpx.CleanPath(r.URL.Path):
			writeError(w, http.StatusNotFound)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

var errorBodies = map[int]string{
	http.StatusBadRequest:          "bad request",
	http.StatusForbidden:           "forbidden",
	http.StatusNotFound:            "not found",
	http.StatusMethodNotAllowed:    "method not allowed",
	http.StatusInternalServerError: "internal error",
}

// writeError writes a short fixed plain-text body with no detail.
func writeError(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	io.WriteString(w, errorBodies[status]+"\n")
}
