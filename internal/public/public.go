// Package public is the public listener: its routes, error format, and
// http.Server settings.
package public

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/Vacuumware/js-server/internal/httpx"
)

// Pinger is the part of the store /healthz needs.
type Pinger interface {
	Ping(ctx context.Context) error
}

// NewServer returns the public http.Server with the spec §4 limits.
func NewServer(h http.Handler, errLog *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		// Without this, net/http answers "OPTIONS *" itself with 200,
		// bypassing the handler's 404 and common headers.
		DisableGeneralOptionsHandler: true,
		ErrorLog:                     slog.NewLogLogger(errLog.Handler(), slog.LevelWarn),
	}
}

// NewHandler returns the public handler. Only the routes registered here
// exist; everything else answers 404 {"error":"not_found"}.
func NewHandler(db Pinger, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthz(db, log))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found")
	})
	return wrap(mux, log)
}

// wrap sets headers common to every public response, recovers panics, and
// answers unclean paths itself so the mux never redirects.
func wrap(next http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				log.Error("public handler panic", "panic", v)
				writeError(w, http.StatusInternalServerError, "internal")
			}
		}()
		if !httpx.CleanPath(r.URL.Path) {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func healthz(db Pinger, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if err := db.Ping(ctx); err != nil {
			log.Error("healthz: database ping failed", "err", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, "unavailable")
			return
		}
		io.WriteString(w, "ok")
	}
}

// writeError writes the fixed public JSON error body. code must be one of
// the fixed codes; it is never built from request data.
func writeError(w http.ResponseWriter, status int, code string) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	io.WriteString(w, `{"error":"`+code+`"}`)
}
