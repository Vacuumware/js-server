// Package public is the public listener: its routes, error format, and
// http.Server settings (spec §7).
package public

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/Vacuumware/js-server/internal/antispam"
	"github.com/Vacuumware/js-server/internal/httpx"
	"github.com/Vacuumware/js-server/internal/modules"
	"github.com/Vacuumware/js-server/internal/names"
)

// Store is the part of the database the public listener uses.
type Store interface {
	Ping(ctx context.Context) error
	InsertSubmission(ctx context.Context, site, module, origin string, data []byte, now time.Time) error
}

// Config configures a Handler.
type Config struct {
	Store    Store
	Log      *slog.Logger
	Key      []byte // timing-token HMAC key; memory only
	ClientIP antispam.ClientIP
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Handler serves the public routes from the caches last set with SetSites.
type Handler struct {
	cfg      Config
	sites    atomic.Pointer[map[string]*Site]
	perIP    *antispam.Limiter
	perToken *antispam.Limiter
	http     http.Handler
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

// NewHandler returns the public handler with no sites. Only the routes
// registered here exist; everything else answers 404 {"error":"not_found"}.
func NewHandler(cfg Config) *Handler {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	h := &Handler{
		cfg:      cfg,
		perIP:    antispam.NewLimiter(antispam.IPLimit, antispam.MaxKeys),
		perToken: antispam.NewLimiter(antispam.TokenLimit, antispam.MaxKeys),
	}
	h.SetSites(nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", h.healthz)
	mux.HandleFunc("/s/{file}", h.script)
	mux.HandleFunc("/t/{site}", h.token)
	mux.HandleFunc("/in/{site}/{module}", h.submit)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		h.reject(w, routeOther, "", "", http.StatusNotFound, "not_found")
	})
	h.http = wrap(mux, cfg.Log)
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.http.ServeHTTP(w, r)
}

// SetSites atomically replaces the served scripts and allowlists.
func (h *Handler) SetSites(sites map[string]*Site) {
	if sites == nil {
		sites = map[string]*Site{}
	}
	h.sites.Store(&sites)
}

// ScriptInfo returns the size and ETag of the script currently served for
// a site, or ok false when none is served.
func (h *Handler) ScriptInfo(name string) (size int, etag string, ok bool) {
	s := h.site(name)
	if s == nil {
		return 0, "", false
	}
	return len(s.Script), s.ETag, true
}

// site returns the cached site for a name that passes the name rule.
func (h *Handler) site(name string) *Site {
	if !names.Valid(name) {
		return nil
	}
	return (*h.sites.Load())[name]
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
			log.Info("rejected", "route", routeOther, "reason", "not_found")
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) healthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		h.reject(w, "healthz", "", "", http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := h.cfg.Store.Ping(ctx); err != nil {
		h.cfg.Log.Error("healthz: database ping failed", "err", err)
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, "unavailable")
		return
	}
	io.WriteString(w, "ok")
}

// unservedScriptHeaders are request headers /s/<site>.js ignores. Without
// them ServeContent never answers 206, 412, or 416 (its error bodies are
// plain text, not the public JSON format); only If-None-Match is honoured.
var unservedScriptHeaders = []string{"Range", "If-Range", "If-Match", "If-Unmodified-Since", "If-Modified-Since"}

// script serves GET|HEAD /s/<site>.js. ServeContent answers If-None-Match
// with 304 and HEAD without a body.
func (h *Handler) script(w http.ResponseWriter, r *http.Request) {
	name, ok := modules.ModuleName(r.PathValue("file"))
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		h.reject(w, "script", name, "", http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	site := h.site(name)
	if !ok || site == nil {
		h.logReject("script", name, "", "not_found")
		hd := w.Header()
		hd.Set("Content-Type", "text/plain; charset=utf-8")
		hd.Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, "not found")
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", "application/javascript; charset=utf-8")
	hd.Set("Cache-Control", "public, max-age=300")
	hd.Set("ETag", site.ETag)
	for _, k := range unservedScriptHeaders {
		r.Header.Del(k)
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(site.Script))
}

// routeOther labels rejections of paths that match no public route.
const routeOther = "other"

// logReject logs a public rejection by reason code. site and module are
// logged only if they pass the name rule, so request data cannot inject log
// lines. Routes without a site in the path ("healthz", routeOther) log
// neither.
func (h *Handler) logReject(route, site, module, reason string) {
	attrs := []any{"route", route}
	if route != "healthz" && route != routeOther {
		attrs = append(attrs, "site", safeName(site))
	}
	attrs = append(attrs, "reason", reason)
	if route == "in" {
		attrs = append(attrs, "module", safeName(module))
	}
	h.cfg.Log.Info("rejected", attrs...)
}

func safeName(s string) string {
	if names.Valid(s) {
		return s
	}
	return "invalid"
}

// writeError writes the fixed public JSON error body. code must be one of
// the fixed codes; it is never built from request data.
func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, `{"error":"`+code+`"}`)
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	io.WriteString(w, body)
}
