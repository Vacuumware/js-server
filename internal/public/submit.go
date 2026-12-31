package public

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Vacuumware/js-server/internal/antispam"
)

// MaxBody is the largest accepted /in request body.
const MaxBody = 16 << 10

// token serves GET /t/<site>: a fresh timing token for a registered origin.
func (h *Handler) token(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("Cache-Control", "no-store")
	hd.Set("Vary", "Origin")
	name := r.PathValue("site")
	if r.Method != http.MethodGet {
		hd.Set("Allow", "GET")
		h.reject(w, "t", name, "", http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	site := h.site(name)
	if site == nil {
		h.reject(w, "t", name, "", http.StatusNotFound, "not_found")
		return
	}
	origin, ok := allowedOrigin(r, site)
	if !ok {
		h.reject(w, "t", name, "", http.StatusForbidden, "origin")
		return
	}
	hd.Set("Access-Control-Allow-Origin", origin)
	if status, code := h.limitIP(r); status != 0 {
		h.reject(w, "t", name, "", status, code)
		return
	}
	tok, err := antispam.IssueToken(h.cfg.Key, name, origin, h.cfg.Now())
	if err != nil {
		h.cfg.Log.Error("issue token", "err", err)
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, http.StatusOK, `{"token":"`+tok+`","min_age_ms":`+
		strconv.FormatInt(antispam.TokenMinAge.Milliseconds(), 10)+`,"max_age_ms":`+
		strconv.FormatInt(antispam.TokenMaxAge.Milliseconds(), 10)+`}`)
}

// submit serves POST /in/<site>/<module>. The checks run in the order of
// spec §7 and the first failing one answers.
func (h *Handler) submit(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("Cache-Control", "no-store")
	hd.Set("Vary", "Origin")
	name, module := r.PathValue("site"), r.PathValue("module")
	reject := func(status int, code string) { h.reject(w, "in", name, module, status, code) }
	if r.Method != http.MethodPost {
		hd.Set("Allow", "POST")
		reject(http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}

	site := h.site(name)
	if site == nil || !site.Modules[module] {
		reject(http.StatusNotFound, "not_found")
		return
	}
	origin, ok := allowedOrigin(r, site)
	if !ok {
		reject(http.StatusForbidden, "origin")
		return
	}
	hd.Set("Access-Control-Allow-Origin", origin)
	if status, code := h.limitIP(r); status != 0 {
		reject(status, code)
		return
	}
	if !plainTextUTF8(r.Header) {
		reject(http.StatusUnsupportedMediaType, "content_type")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		reject(http.StatusRequestEntityTooLarge, "too_large")
		return
	case err != nil:
		reject(http.StatusBadRequest, "bad_request")
		return
	}
	env, ok := parseEnvelope(body)
	if !ok {
		reject(http.StatusBadRequest, "bad_request")
		return
	}
	if env.hp != "" {
		h.logReject("in", name, module, "honeypot")
		writeJSON(w, http.StatusAccepted, `{"ok":true}`)
		return
	}
	now := h.cfg.Now()
	tok, err := antispam.VerifyToken(h.cfg.Key, env.t, name, origin, now)
	if err != nil {
		reject(http.StatusForbidden, "token")
		return
	}
	if !h.perToken.Allow(tok.Nonce, now, tok.Expires()) {
		reject(http.StatusTooManyRequests, "rate_limited")
		return
	}
	var data bytes.Buffer
	if err := json.Compact(&data, env.data); err != nil {
		reject(http.StatusBadRequest, "bad_request")
		return
	}
	if err := h.cfg.Store.InsertSubmission(r.Context(), name, module, origin, data.Bytes(), now); err != nil {
		h.cfg.Log.Error("store submission", "site", name, "module", module, "err", err)
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, http.StatusAccepted, `{"ok":true}`)
}

func (h *Handler) reject(w http.ResponseWriter, route, site, module string, status int, code string) {
	h.logReject(route, site, module, code)
	writeError(w, status, code)
}

// limitIP derives the client IP and applies the shared per-IP limit. It
// returns a zero status when the request may continue.
func (h *Handler) limitIP(r *http.Request) (int, string) {
	key, ok := h.cfg.ClientIP.Key(r)
	if !ok {
		return http.StatusBadRequest, "bad_request"
	}
	now := h.cfg.Now()
	if !h.perIP.Allow(key, now, now.Add(antispam.IPWindow)) {
		return http.StatusTooManyRequests, "rate_limited"
	}
	return 0, ""
}

// allowedOrigin returns the request's single Origin header if it is
// registered for the site, compared byte for byte. A missing, repeated, or
// "null" Origin fails.
func allowedOrigin(r *http.Request, site *Site) (string, bool) {
	values := r.Header.Values("Origin")
	if len(values) != 1 || values[0] == "null" || !site.Origins[values[0]] {
		return "", false
	}
	return values[0], true
}

// plainTextUTF8 reports whether the request has exactly one Content-Type
// header naming the media type text/plain, with no parameter other than an
// optional charset of utf-8. Media type, parameter names, and the charset
// value are case-insensitive, as HTTP defines them.
//
// Any "*" is rejected before parsing: mime.ParseMediaType decodes RFC 2231
// extended parameters (charset*=, charset*0=), which can replace an explicit
// charset. No accepted value contains "*", so nothing valid is lost.
//
// Non-ASCII bytes are rejected before parsing too, because
// mime.ParseMediaType trims Unicode whitespace such as U+00A0.
func plainTextUTF8(h http.Header) bool {
	values := h.Values("Content-Type")
	if len(values) != 1 || strings.Contains(values[0], "*") || !isASCII(values[0]) {
		return false
	}
	mt, params, err := mime.ParseMediaType(values[0])
	if err != nil || mt != "text/plain" {
		return false
	}
	for k, v := range params {
		if k != "charset" || !strings.EqualFold(v, "utf-8") {
			return false
		}
	}
	return true
}

type envelope struct {
	t, hp string
	data  json.RawMessage
}

// parseEnvelope accepts exactly {"t": string, "hp": string, "data": object}
// in valid UTF-8: every key once, no other keys, nothing after the object.
// encoding/json's struct decoding is not used because it matches keys
// case-insensitively and lets repeated keys overwrite each other.
func parseEnvelope(body []byte) (envelope, bool) {
	var env envelope
	if !utf8.Valid(body) {
		return env, false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return env, false
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		key, isKey := tok.(string)
		if err != nil || !isKey || seen[key] {
			return env, false
		}
		seen[key] = true
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return env, false
		}
		switch key {
		case "t":
			if !jsonString(raw, &env.t) {
				return env, false
			}
		case "hp":
			if !jsonString(raw, &env.hp) {
				return env, false
			}
		case "data":
			if raw[0] != '{' {
				return env, false
			}
			env.data = raw
		default:
			return env, false
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return env, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return env, false
	}
	return env, len(seen) == 3
}

func jsonString(raw json.RawMessage, dst *string) bool {
	return raw[0] == '"' && json.Unmarshal(raw, dst) == nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
