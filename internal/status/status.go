// Package status is the loopback-only, read-only status listener: Host
// checks, its routes, error format, and http.Server settings.
package status

import (
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Vacuumware/js-server/internal/httpx"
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
// values, compared case-insensitively.
func NewHandler(hosts []string, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound)
	})
	return wrap(mux, hosts, log)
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
