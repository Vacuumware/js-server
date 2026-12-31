package public

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Vacuumware/js-server/internal/antispam"
	"github.com/Vacuumware/js-server/internal/modules"
	"github.com/Vacuumware/js-server/internal/store"
)

type submission struct {
	site, module, origin, data string
	at                         time.Time
}

type fakeStore struct {
	pingErr, insertErr error
	rows               []submission
}

func (f *fakeStore) Ping(context.Context) error { return f.pingErr }

func (f *fakeStore) InsertSubmission(_ context.Context, site, module, origin string, data []byte, now time.Time) error {
	if f.insertErr != nil {
		return f.insertErr
	}
	f.rows = append(f.rows, submission{site, module, origin, string(data), now})
	return nil
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

var testKey = bytes.Repeat([]byte{0x42}, antispam.KeySize)

const (
	bakeries      = "https://bakeries.example"
	bakeriesWWW   = "https://www.bakeries.example"
	florists      = "https://florists.example"
	feedbackSrc   = "jss.warm();\n"
	surveySrc     = "var x = 1; // trailing comment"
	startUnixMsec = 1_800_000_000_000
)

// harness is a handler over a fake store with a settable clock and two
// sites: bakeries (two origins, popover enabled, survey enabled but not
// loaded) and florists (one origin, nothing enabled).
type harness struct {
	h     *Handler
	store *fakeStore
	now   time.Time
	logs  *bytes.Buffer
}

func newHarness(t *testing.T, clientIP antispam.ClientIP) *harness {
	t.Helper()
	hs := &harness{store: &fakeStore{}, now: time.UnixMilli(startUnixMsec), logs: &bytes.Buffer{}}
	hs.h = NewHandler(Config{
		Store:    hs.store,
		Log:      slog.New(slog.NewTextHandler(hs.logs, nil)),
		Key:      testKey,
		ClientIP: clientIP,
		Now:      func() time.Time { return hs.now },
	})
	hs.h.SetSites(BuildSites([]store.Site{
		{Name: "bakeries", Origins: []string{bakeries, bakeriesWWW}, Modules: []string{"popover", "survey"}},
		{Name: "florists", Origins: []string{florists}},
	}, []modules.Module{{Name: "popover", Source: []byte(feedbackSrc)}}))
	return hs
}

type req struct {
	method, target string
	header         http.Header
	body           string
	remote         string
}

func (hs *harness) do(r req) *httptest.ResponseRecorder {
	if r.method == "" {
		r.method = http.MethodGet
	}
	hr := httptest.NewRequest(r.method, r.target, strings.NewReader(r.body))
	for k, v := range r.header {
		hr.Header[k] = v
	}
	if r.remote != "" {
		hr.RemoteAddr = r.remote
	}
	rec := httptest.NewRecorder()
	hs.h.ServeHTTP(rec, hr)
	return rec
}

func originHeader(o string) http.Header { return http.Header{"Origin": {o}} }

// token fetches a token for site and origin and advances the clock past the
// minimum age.
func (hs *harness) token(t *testing.T, site, origin string) string {
	t.Helper()
	rec := hs.do(req{target: "/t/" + site, header: originHeader(origin)})
	if rec.Code != http.StatusOK {
		t.Fatalf("token = %d %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	tok, _, _ := strings.Cut(strings.TrimPrefix(body, `{"token":"`), `"`)
	hs.now = hs.now.Add(3 * time.Second)
	return tok
}

func submitHeader(origin string) http.Header {
	return http.Header{"Origin": {origin}, "Content-Type": {"text/plain;charset=UTF-8"}}
}

func envelopeBody(tok, hp, data string) string {
	return `{"t":"` + tok + `","hp":"` + hp + `","data":` + data + `}`
}

func TestNotFoundEverywhereElse(t *testing.T) {
	hs := newHarness(t, antispam.ClientIP{})
	paths := []string{
		"/", "/style.css", "/export.jsonl", "/export.jsonl?after_id=0",
		"/debug/pprof/", "/debug/pprof/heap", "/debug/vars",
		"/healthz/", "/a/../healthz", "//healthz", "/s/../x.js", "/s/", "/s/bakeries.js/",
		"/in/blog/..%2f..%2fetc%2fpasswd", "/in/bakeries", "/in/bakeries/popover/", "/in/bakeries/popover/x",
		"/t/bakeries/", "/t/", "/t", "/s", "/in",
	}
	for _, p := range paths {
		for _, m := range []string{http.MethodGet, http.MethodPost} {
			rec := hs.do(req{method: m, target: p})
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
	for _, c := range []struct {
		err  error
		code int
		body string
	}{
		{nil, http.StatusOK, "ok"},
		{errors.New("SQL logic error: no such table: secret_path"), http.StatusServiceUnavailable, "unavailable"},
	} {
		hs := newHarness(t, antispam.ClientIP{})
		hs.store.pingErr = c.err
		rec := hs.do(req{target: "/healthz"})
		if rec.Code != c.code || rec.Body.String() != c.body {
			t.Errorf("healthz = %d %q, want %d %q", rec.Code, rec.Body.String(), c.code, c.body)
		}
		h := rec.Header()
		if h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Content-Type") != "text/plain; charset=utf-8" || h.Get("Set-Cookie") != "" {
			t.Errorf("healthz headers = %v", h)
		}
	}
	rec := newHarness(t, antispam.ClientIP{}).do(req{method: http.MethodPost, target: "/healthz"})
	if rec.Code != http.StatusMethodNotAllowed || rec.Body.String() != `{"error":"method_not_allowed"}` {
		t.Errorf("POST /healthz = %d %q", rec.Code, rec.Body.String())
	}
}

func TestScript(t *testing.T) {
	hs := newHarness(t, antispam.ClientIP{})
	rec := hs.do(req{target: "/s/bakeries.js"})
	body := rec.Body.String()
	want := string(modules.Assemble("bakeries", []modules.Module{{Name: "popover", Source: []byte(feedbackSrc)}}))
	if rec.Code != http.StatusOK || body != want {
		t.Fatalf("script = %d\n%s\nwant\n%s", rec.Code, body, want)
	}
	h := rec.Header()
	etag := modules.ETag([]byte(want))
	if h.Get("Content-Type") != "application/javascript; charset=utf-8" || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Cache-Control") != "public, max-age=300" || h.Get("ETag") != etag || h.Get("Set-Cookie") != "" {
		t.Errorf("script headers = %v", h)
	}
	if strings.Contains(body, "v1.") || strings.Contains(body, "survey") {
		t.Error("script holds a token or a module that is not loaded")
	}

	rec = hs.do(req{target: "/s/bakeries.js", header: http.Header{"If-None-Match": {etag}}})
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Errorf("If-None-Match = %d %q", rec.Code, rec.Body.String())
	}
	rec = hs.do(req{target: "/s/bakeries.js", header: http.Header{"If-None-Match": {`"other"`}}})
	if rec.Code != http.StatusOK {
		t.Errorf("stale If-None-Match = %d", rec.Code)
	}
	rec = hs.do(req{method: http.MethodHead, target: "/s/bakeries.js"})
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("ETag") != etag {
		t.Errorf("HEAD = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}

	rec = hs.do(req{target: "/s/florists.js"})
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "/* module:") {
		t.Errorf("runtime-only script = %d %q", rec.Code, rec.Body.String())
	}

	for _, p := range []string{"/s/printshops.js", "/s/bakeries", "/s/Bakeries.js", "/s/bakeries.JS", "/s/.js",
		"/s/bakeries.js.js", "/s/-bakeries.js", "/s/bakeries%00.js", "/s/bak%2feries.js", "/s/b%C3%A4ckerei.js",
		"/s/" + strings.Repeat("a", 33) + ".js", "/s/bakeries.js?x=1x"} {
		rec := hs.do(req{target: p})
		if p == "/s/bakeries.js?x=1x" {
			if rec.Code != http.StatusOK {
				t.Errorf("query string = %d", rec.Code)
			}
			continue
		}
		h := rec.Header()
		if rec.Code != http.StatusNotFound || rec.Body.String() != "not found" || h.Get("Cache-Control") != "no-store" ||
			h.Get("Content-Type") != "text/plain; charset=utf-8" || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s = %d %q %v", p, rec.Code, rec.Body.String(), h)
		}
	}
	// Only If-None-Match is honoured: range and other conditional headers
	// never produce 206, 412, or 416, whose bodies would not be the public
	// format.
	for name, hd := range map[string]http.Header{
		"unsatisfiable range": {"Range": {"bytes=999999-"}},
		"malformed range":     {"Range": {"bytes=x-y"}},
		"partial range":       {"Range": {"bytes=0-3"}},
		"many ranges":         {"Range": {"bytes=0-1,2-3,4-5"}},
		"if-range":            {"Range": {"bytes=0-3"}, "If-Range": {etag}},
		"if-match other":      {"If-Match": {`"other"`}},
		"if-match garbage":    {"If-Match": {"\x01"}},
		"if-unmodified-since": {"If-Unmodified-Since": {"Mon, 02 Jan 2006 15:04:05 GMT"}},
		"if-modified-since":   {"If-Modified-Since": {"Mon, 02 Jan 2096 15:04:05 GMT"}},
	} {
		rec := hs.do(req{target: "/s/bakeries.js", header: hd})
		if rec.Code != http.StatusOK || rec.Body.String() != want ||
			rec.Header().Get("Content-Type") != "application/javascript; charset=utf-8" || rec.Header().Get("Content-Range") != "" {
			t.Errorf("%s = %d %q %v", name, rec.Code, rec.Body.String(), rec.Header())
		}
	}
	rec = hs.do(req{target: "/s/bakeries.js", header: http.Header{"If-None-Match": {etag}, "Range": {"bytes=999999-"}}})
	if rec.Code != http.StatusNotModified {
		t.Errorf("If-None-Match with range = %d", rec.Code)
	}

	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodOptions, http.MethodDelete} {
		rec := hs.do(req{method: m, target: "/s/bakeries.js"})
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s script = %d %v", m, rec.Code, rec.Header())
		}
	}
}

func TestTokenEndpoint(t *testing.T) {
	hs := newHarness(t, antispam.ClientIP{})
	for _, o := range []string{bakeries, bakeriesWWW} {
		rec := hs.do(req{target: "/t/bakeries", header: originHeader(o)})
		h := rec.Header()
		if rec.Code != http.StatusOK || h.Get("Access-Control-Allow-Origin") != o || h.Get("Vary") != "Origin" ||
			h.Get("Cache-Control") != "no-store" || h.Get("Content-Type") != "application/json" ||
			h.Get("Access-Control-Allow-Credentials") != "" || h.Get("Set-Cookie") != "" {
			t.Errorf("token for %s = %d %v", o, rec.Code, h)
		}
		body := rec.Body.String()
		if !strings.HasPrefix(body, `{"token":"v1.1800000000000.`) || !strings.HasSuffix(body, `","min_age_ms":2000,"max_age_ms":7200000}`) {
			t.Errorf("token body = %s", body)
		}
	}
	rejected := map[string]http.Header{
		"missing":       {},
		"null":          originHeader("null"),
		"empty":         originHeader(""),
		"unlisted":      originHeader("https://printshops.example"),
		"other site":    originHeader(florists),
		"trailing /":    originHeader(bakeries + "/"),
		"uppercase":     originHeader("https://Bakeries.example"),
		"default port":  originHeader(bakeries + ":443"),
		"http scheme":   originHeader("http://bakeries.example"),
		"two headers":   {"Origin": {bakeries, bakeries}},
		"space":         originHeader(" " + bakeries),
		"wildcard":      originHeader("*"),
		"list in value": originHeader(bakeries + " " + bakeriesWWW),
	}
	for name, hd := range rejected {
		rec := hs.do(req{target: "/t/bakeries", header: hd})
		if rec.Code != http.StatusForbidden || rec.Body.String() != `{"error":"origin"}` ||
			rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Vary") != "Origin" {
			t.Errorf("origin %s = %d %q %v", name, rec.Code, rec.Body.String(), rec.Header())
		}
	}
	for _, p := range []string{"/t/printshops", "/t/Bakeries", "/t/bak_eries", "/t/" + strings.Repeat("a", 33)} {
		rec := hs.do(req{target: p, header: originHeader(bakeries)})
		if rec.Code != http.StatusNotFound || rec.Body.String() != `{"error":"not_found"}` {
			t.Errorf("%s = %d %q", p, rec.Code, rec.Body.String())
		}
	}
	for _, m := range []string{http.MethodHead, http.MethodPost, http.MethodOptions, http.MethodPut} {
		rec := hs.do(req{method: m, target: "/t/bakeries", header: originHeader(bakeries)})
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET" ||
			rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s /t = %d %v", m, rec.Code, rec.Header())
		}
	}
}

func TestSubmitAccepted(t *testing.T) {
	hs := newHarness(t, antispam.ClientIP{})
	tok := hs.token(t, "bakeries", bakeriesWWW)
	data := "{ \"message\" : \"Hello\\u0021 \\u202e\",\n \"path\": \"/\", \"nested\": {\"b\": 1, \"a\": [1, 2]} }"
	rec := hs.do(req{method: http.MethodPost, target: "/in/bakeries/popover", header: submitHeader(bakeriesWWW),
		body: envelopeBody(tok, "", data)})
	h := rec.Header()
	if rec.Code != http.StatusAccepted || rec.Body.String() != `{"ok":true}` ||
		h.Get("Access-Control-Allow-Origin") != bakeriesWWW || h.Get("Vary") != "Origin" || h.Get("Cache-Control") != "no-store" {
		t.Fatalf("submit = %d %q %v", rec.Code, rec.Body.String(), h)
	}
	want := `{"message":"Hello\u0021 \u202e","path":"/","nested":{"b":1,"a":[1,2]}}`
	if len(hs.store.rows) != 1 {
		t.Fatalf("rows = %v", hs.store.rows)
	}
	got := hs.store.rows[0]
	if got.site != "bakeries" || got.module != "popover" || got.origin != bakeriesWWW || got.data != want || !got.at.Equal(hs.now) {
		t.Errorf("stored %+v, want data %s", got, want)
	}
}

func TestSubmitChecksInOrder(t *testing.T) {
	hs := newHarness(t, antispam.ClientIP{})
	tok := hs.token(t, "bakeries", bakeries)
	good := envelopeBody(tok, "", `{"message":"hi"}`)
	cases := []struct {
		name, target string
		header       http.Header
		body         string
		code         int
		want         string
		acao         bool
	}{
		{"unknown site", "/in/printshops/popover", submitHeader(bakeries), good, 404, "not_found", false},
		{"invalid site", "/in/Bakeries/popover", submitHeader(bakeries), good, 404, "not_found", false},
		{"module not enabled", "/in/florists/popover", submitHeader(florists), good, 404, "not_found", false},
		{"module enabled but not loaded", "/in/bakeries/survey", submitHeader(bakeries), good, 404, "not_found", false},
		{"invalid module", "/in/bakeries/Popover", submitHeader(bakeries), good, 404, "not_found", false},
		{"missing origin", "/in/bakeries/popover", http.Header{"Content-Type": {"text/plain"}}, good, 403, "origin", false},
		{"null origin", "/in/bakeries/popover", submitHeader("null"), good, 403, "origin", false},
		{"other site's origin", "/in/bakeries/popover", submitHeader(florists), good, 403, "origin", false},
		{"no content type", "/in/bakeries/popover", originHeader(bakeries), good, 415, "content_type", true},
		{"json", "/in/bakeries/popover", http.Header{"Origin": {bakeries}, "Content-Type": {"application/json"}}, good, 415, "content_type", true},
		{"latin1", "/in/bakeries/popover", http.Header{"Origin": {bakeries}, "Content-Type": {"text/plain; charset=latin1"}}, good, 415, "content_type", true},
		{"non-ASCII space", "/in/bakeries/popover", http.Header{"Origin": {bakeries}, "Content-Type": {"text/plain\u00a0"}}, good, 415, "content_type", true},
		{"too large", "/in/bakeries/popover", submitHeader(bakeries), strings.Repeat(" ", MaxBody+1), 413, "too_large", true},
		{"extra key", "/in/bakeries/popover", submitHeader(bakeries), `{"t":"` + tok + `","hp":"","data":{},"x":1}`, 400, "bad_request", true},
		{"bad token", "/in/bakeries/popover", submitHeader(bakeries), envelopeBody("v1.x", "", `{}`), 403, "token", true},
		{"token for other origin", "/in/bakeries/popover", submitHeader(bakeriesWWW), good, 403, "token", true},
	}
	for _, c := range cases {
		rec := hs.do(req{method: http.MethodPost, target: c.target, header: c.header, body: c.body})
		if rec.Code != c.code || rec.Body.String() != `{"error":"`+c.want+`"}` {
			t.Errorf("%s = %d %q, want %d %s", c.name, rec.Code, rec.Body.String(), c.code, c.want)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin") != ""; got != c.acao {
			t.Errorf("%s ACAO = %q", c.name, rec.Header().Get("Access-Control-Allow-Origin"))
		}
		if rec.Header().Get("Vary") != "Origin" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s headers = %v", c.name, rec.Header())
		}
	}
	if len(hs.store.rows) != 0 {
		t.Errorf("rejected submissions stored: %v", hs.store.rows)
	}
	for _, m := range []string{http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut} {
		rec := hs.do(req{method: m, target: "/in/bakeries/popover", header: submitHeader(bakeries)})
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" {
			t.Errorf("%s /in = %d %v", m, rec.Code, rec.Header())
		}
	}
}

func TestSubmitBodyLimit(t *testing.T) {
	hs := newHarness(t, antispam.ClientIP{})
	tok := hs.token(t, "bakeries", bakeries)
	padding := MaxBody - len(envelopeBody(tok, "", `{"message":""}`))
	body := envelopeBody(tok, "", `{"message":"`+strings.Repeat("a", padding)+`"}`)
	if len(body) != MaxBody {
		t.Fatalf("body length %d", len(body))
	}
	rec := hs.do(req{method: http.MethodPost, target: "/in/bakeries/popover", header: submitHeader(bakeries), body: body})
	if rec.Code != http.StatusAccepted {
		t.Errorf("body of exactly %d bytes = %d %s", MaxBody, rec.Code, rec.Body)
	}
	rec = hs.do(req{method: http.MethodPost, target: "/in/bakeries/popover", header: submitHeader(bakeries), body: body + " "})
	if rec.Code != http.StatusRequestEntityTooLarge || rec.Body.String() != `{"error":"too_large"}` {
		t.Errorf("body of %d bytes = %d %s", MaxBody+1, rec.Code, rec.Body)
	}
}

func TestHoneypot(t *testing.T) {
	hs := newHarness(t, antispam.ClientIP{})
	tok := hs.token(t, "bakeries", bakeries)
	for _, b := range []string{envelopeBody(tok, "https://spam.example", `{}`), envelopeBody("garbage", "x", `{}`)} {
		rec := hs.do(req{method: http.MethodPost, target: "/in/bakeries/popover", header: submitHeader(bakeries), body: b})
		if rec.Code != http.StatusAccepted || rec.Body.String() != `{"ok":true}` {
			t.Errorf("honeypot = %d %s", rec.Code, rec.Body)
		}
	}
	if len(hs.store.rows) != 0 {
		t.Errorf("honeypot stored rows: %v", hs.store.rows)
	}
	if !strings.Contains(hs.logs.String(), "reason=honeypot") {
		t.Errorf("honeypot not logged: %s", hs.logs)
	}
}

func TestContentType(t *testing.T) {
	cases := map[string]bool{
		"text/plain":                         true,
		"text/plain;charset=UTF-8":           true,
		"text/plain; charset=utf-8":          true,
		"Text/Plain; Charset=\"utf-8\"":      true,
		"text/plain;charset=latin1":          false,
		"text/plain;charset=utf8":            false,
		"text/plain;charset=":                false,
		"text/plain; format=flowed":          false,
		"text/plain;charset=utf-8;charset=x": false,
		"text/html":                          false,
		"application/json":                   false,
		"multipart/form-data; boundary=x":    false,
		"application/x-www-form-urlencoded":  false,
		"text/plainx":                        false,
		"text/plain;":                        true, // trailing semicolon: an empty parameter list
		"":                                   false,
		"text/plain charset=utf-8":           false,
		"tëxt/plain":                         false,
		"text/plain\u00a0":                   false, // non-breaking space, trimmed by mime.ParseMediaType
		"\u00a0text/plain":                   false,
		"text/plain;charset=utf-8\u00a0":     false,
		"text/plain\xa0":                     false, // raw non-ASCII byte, not valid UTF-8
		// RFC 2231 extended parameters must not override or stand in for charset.
		"text/plain;charset=latin1;charset*=utf-8''utf-8": false,
		"text/plain;charset*=utf-8''utf-8;charset=latin1": false,
		"text/plain;charset*=utf-8''utf-8":                false,
		"text/plain;charset*0=utf-;charset*1=8":           false,
		"text/plain;charset=latin1;charset*0=utf-8":       false,
		"text/plain;Charset=latin1;charset=utf-8":         false,
		"text/plain;charset=\"utf-8\";charset*=utf-8''x":  false,
		"text/plain;charset=utf-8;x*=utf-8''y":            false,
		"text/plain;charset=\"utf-8*\"":                   false,
	}
	for v, want := range cases {
		if got := plainTextUTF8(http.Header{"Content-Type": {v}}); got != want {
			t.Errorf("Content-Type %q = %v, want %v", v, got, want)
		}
	}
	if plainTextUTF8(http.Header{}) || plainTextUTF8(http.Header{"Content-Type": {"text/plain", "text/plain"}}) {
		t.Error("missing or repeated Content-Type accepted")
	}
}

func TestParseEnvelope(t *testing.T) {
	good := []struct {
		body, t, hp, data string
	}{
		{`{"t":"a","hp":"","data":{}}`, "a", "", `{}`},
		{` { "data" : {"x":[1,{"y":null}]} , "hp" : "h", "t" : "" } `, "", "h", `{"x":[1,{"y":null}]}`},
		{`{"t":"a","hp":"","data":{"k":"\u202e","k":"dup"}}`, "a", "", `{"k":"\u202e","k":"dup"}`},
		{`{"\u0074":"a","hp":"","data":{}}`, "a", "", `{}`},
	}
	for _, g := range good {
		env, ok := parseEnvelope([]byte(g.body))
		if !ok || env.t != g.t || env.hp != g.hp || string(env.data) != g.data {
			t.Errorf("parseEnvelope(%s) = %+v %v", g.body, env, ok)
		}
	}
	bad := []string{
		``, ` `, `null`, `[]`, `"x"`, `{}`,
		`{"t":"a","hp":""}`,
		`{"t":"a","data":{}}`,
		`{"hp":"","data":{}}`,
		`{"t":"a","hp":"","data":{},"x":1}`,
		`{"t":"a","hp":"","data":{},"t":"b"}`,
		`{"T":"a","hp":"","data":{}}`,
		`{"t":"a","HP":"","data":{}}`,
		`{"t":"a","hp":"","Data":{}}`,
		`{"t":1,"hp":"","data":{}}`,
		`{"t":null,"hp":"","data":{}}`,
		`{"t":"a","hp":null,"data":{}}`,
		`{"t":"a","hp":false,"data":{}}`,
		`{"t":"a","hp":"","data":[]}`,
		`{"t":"a","hp":"","data":null}`,
		`{"t":"a","hp":"","data":"{}"}`,
		`{"t":"a","hp":"","data":{}}x`,
		`{"t":"a","hp":"","data":{}}{}`,
		`{"t":"a","hp":"","data":{}`,
		`{"t":"a","hp":"","data":{},}`,
		`{"t":"a" "hp":"","data":{}}`,
		"{\"t\":\"a\xff\",\"hp\":\"\",\"data\":{}}",
		"{\"t\":\"a\",\"hp\":\"\",\"data\":{\"k\":\"\xc3\"}}",
		`{'t':"a","hp":"","data":{}}`,
	}
	for _, b := range bad {
		if env, ok := parseEnvelope([]byte(b)); ok {
			t.Errorf("parseEnvelope(%q) accepted: %+v", b, env)
		}
	}
}

func TestPerIPLimitSharedByTokenAndSubmit(t *testing.T) {
	hs := newHarness(t, antispam.ClientIP{})
	tok := hs.token(t, "bakeries", bakeries) // request 1
	for i := 2; i <= antispam.IPLimit; i++ {
		target, method, hd, body := "/t/bakeries", http.MethodGet, originHeader(bakeries), ""
		if i%2 == 0 {
			// The honeypot answers after the per-IP check without using
			// up the token's own limit.
			target, method, hd, body = "/in/bakeries/popover", http.MethodPost, submitHeader(bakeries), envelopeBody(tok, "bot", `{}`)
		}
		if rec := hs.do(req{method: method, target: target, header: hd, body: body}); rec.Code >= 400 {
			t.Fatalf("request %d = %d %s", i, rec.Code, rec.Body)
		}
	}
	rec := hs.do(req{target: "/t/bakeries", header: originHeader(bakeries)})
	if rec.Code != http.StatusTooManyRequests || rec.Body.String() != `{"error":"rate_limited"}` ||
		rec.Header().Get("Access-Control-Allow-Origin") != bakeries {
		t.Errorf("request 61 on /t = %d %s %v", rec.Code, rec.Body, rec.Header())
	}
	rec = hs.do(req{method: http.MethodPost, target: "/in/bakeries/popover", header: submitHeader(bakeries), body: envelopeBody(tok, "", `{}`)})
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("request 62 on /in = %d", rec.Code)
	}
	if rec := hs.do(req{target: "/t/bakeries", header: originHeader(bakeries), remote: "198.51.100.7:4000"}); rec.Code != http.StatusOK {
		t.Errorf("other IP = %d", rec.Code)
	}
	hs.now = hs.now.Add(time.Minute)
	if rec := hs.do(req{target: "/t/bakeries", header: originHeader(bakeries)}); rec.Code != http.StatusOK {
		t.Errorf("next window = %d", rec.Code)
	}
	if rec := hs.do(req{target: "/s/bakeries.js"}); rec.Code != http.StatusOK {
		t.Errorf("/s is rate limited: %d", rec.Code)
	}
}

func TestPerTokenLimit(t *testing.T) {
	hs := newHarness(t, antispam.ClientIP{})
	tok := hs.token(t, "bakeries", bakeries)
	for i := 1; i <= antispam.TokenLimit+1; i++ {
		remote := "192.0.2." + string(rune('0'+i%10)) + ":1"
		rec := hs.do(req{method: http.MethodPost, target: "/in/bakeries/popover", header: submitHeader(bakeries),
			body: envelopeBody(tok, "", `{}`), remote: remote})
		want := http.StatusAccepted
		if i > antispam.TokenLimit {
			want = http.StatusTooManyRequests
		}
		if rec.Code != want {
			t.Fatalf("submission %d = %d %s, want %d", i, rec.Code, rec.Body, want)
		}
	}
	if len(hs.store.rows) != antispam.TokenLimit {
		t.Errorf("stored %d rows", len(hs.store.rows))
	}
}

// TestPerTokenLimitAtMaxAge checks that an exhausted token stays exhausted
// through the last instant it verifies, exactly at its maximum age.
func TestPerTokenLimitAtMaxAge(t *testing.T) {
	hs := newHarness(t, antispam.ClientIP{})
	tok := hs.token(t, "bakeries", bakeries)
	post := func(i int) int {
		return hs.do(req{method: http.MethodPost, target: "/in/bakeries/popover", header: submitHeader(bakeries),
			body: envelopeBody(tok, "", `{}`), remote: "192.0.2." + strconv.Itoa(i) + ":1"}).Code
	}
	for i := 1; i <= antispam.TokenLimit; i++ {
		if c := post(i); c != http.StatusAccepted {
			t.Fatalf("submission %d = %d", i, c)
		}
	}
	hs.now = time.UnixMilli(startUnixMsec).Add(antispam.TokenMaxAge)
	if c := post(100); c != http.StatusTooManyRequests {
		t.Errorf("exhausted token at exactly max age = %d, want 429", c)
	}
	if len(hs.store.rows) != antispam.TokenLimit {
		t.Errorf("stored %d rows, want %d", len(hs.store.rows), antispam.TokenLimit)
	}
	hs.now = hs.now.Add(time.Millisecond)
	if c := post(101); c != http.StatusForbidden {
		t.Errorf("token after max age = %d, want 403", c)
	}
}

func TestTokenAgeOnSubmit(t *testing.T) {
	hs := newHarness(t, antispam.ClientIP{})
	rec := hs.do(req{target: "/t/bakeries", header: originHeader(bakeries)})
	tok, _, _ := strings.Cut(strings.TrimPrefix(rec.Body.String(), `{"token":"`), `"`)
	post := func() int {
		return hs.do(req{method: http.MethodPost, target: "/in/bakeries/popover", header: submitHeader(bakeries),
			body: envelopeBody(tok, "", `{}`)}).Code
	}
	hs.now = hs.now.Add(1999 * time.Millisecond)
	if c := post(); c != http.StatusForbidden {
		t.Errorf("too young = %d", c)
	}
	hs.now = hs.now.Add(time.Millisecond)
	if c := post(); c != http.StatusAccepted {
		t.Errorf("exactly 2 s = %d", c)
	}
	hs.now = time.UnixMilli(startUnixMsec).Add(2*time.Hour + time.Millisecond)
	if c := post(); c != http.StatusForbidden {
		t.Errorf("expired = %d", c)
	}
}

func TestClientIPOnPublicRoutes(t *testing.T) {
	trusted := antispam.ClientIP{Trusted: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}, Header: "CF-Connecting-IP"}
	hs := newHarness(t, trusted)
	hd := originHeader(bakeries)
	rec := hs.do(req{target: "/t/bakeries", header: hd, remote: "127.0.0.1:5000"})
	if rec.Code != http.StatusBadRequest || rec.Body.String() != `{"error":"bad_request"}` {
		t.Errorf("trusted peer without header = %d %s", rec.Code, rec.Body)
	}
	hd = http.Header{"Origin": {bakeries}, "Cf-Connecting-Ip": {"not-an-ip"}}
	if rec := hs.do(req{target: "/t/bakeries", header: hd, remote: "127.0.0.1:5000"}); rec.Code != http.StatusBadRequest {
		t.Errorf("trusted peer with invalid header = %d", rec.Code)
	}
	// Each visitor behind the proxy gets its own limit.
	for i := 0; i < antispam.IPLimit; i++ {
		hd := http.Header{"Origin": {bakeries}, "Cf-Connecting-Ip": {"203.0.113.9"}}
		hs.do(req{target: "/t/bakeries", header: hd, remote: "127.0.0.1:5000"})
	}
	hd = http.Header{"Origin": {bakeries}, "Cf-Connecting-Ip": {"203.0.113.9"}}
	if rec := hs.do(req{target: "/t/bakeries", header: hd, remote: "127.0.0.1:5000"}); rec.Code != http.StatusTooManyRequests {
		t.Errorf("visitor over limit = %d", rec.Code)
	}
	hd = http.Header{"Origin": {bakeries}, "Cf-Connecting-Ip": {"203.0.113.10"}}
	if rec := hs.do(req{target: "/t/bakeries", header: hd, remote: "127.0.0.1:5000"}); rec.Code != http.StatusOK {
		t.Errorf("other visitor = %d", rec.Code)
	}
	// An untrusted peer cannot choose its key with a forged header.
	for i := 0; i < antispam.IPLimit; i++ {
		hd := http.Header{"Origin": {bakeries}, "Cf-Connecting-Ip": {"198.51.100." + string(rune('0'+i%10))}}
		hs.do(req{target: "/t/bakeries", header: hd, remote: "192.0.2.50:1"})
	}
	hd = http.Header{"Origin": {bakeries}, "Cf-Connecting-Ip": {"198.51.100.99"}}
	if rec := hs.do(req{target: "/t/bakeries", header: hd, remote: "192.0.2.50:1"}); rec.Code != http.StatusTooManyRequests {
		t.Errorf("forged header escaped the peer's limit: %d", rec.Code)
	}
}

func TestStoreErrorGivesFixedBody(t *testing.T) {
	hs := newHarness(t, antispam.ClientIP{})
	hs.store.insertErr = errors.New("SQL logic error: disk I/O error at /var/lib/js-server/js-server.db")
	tok := hs.token(t, "bakeries", bakeries)
	rec := hs.do(req{method: http.MethodPost, target: "/in/bakeries/popover", header: submitHeader(bakeries),
		body: envelopeBody(tok, "", `{}`)})
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != `{"error":"internal"}` {
		t.Errorf("store error = %d %q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(hs.logs.String(), "disk I/O error") {
		t.Error("store error detail not logged")
	}
}

func TestLogsHoldNoSecretsOrVisitorData(t *testing.T) {
	trusted := antispam.ClientIP{Trusted: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}, Header: "X-Forwarded-For"}
	hs := newHarness(t, trusted)
	visitorIP := "203.0.113.77"
	xff := http.Header{"Origin": {bakeries}, "X-Forwarded-For": {visitorIP}}
	rec := hs.do(req{target: "/t/bakeries", header: xff, remote: "127.0.0.1:1"})
	tok, _, _ := strings.Cut(strings.TrimPrefix(rec.Body.String(), `{"token":"`), `"`)
	hs.now = hs.now.Add(3 * time.Second)
	secret := "visitor-typed-secret-text"
	sub := http.Header{"Origin": {bakeries}, "Content-Type": {"text/plain"}, "X-Forwarded-For": {visitorIP}}
	for _, b := range []string{
		envelopeBody(tok, "", `{"message":"`+secret+`"}`),
		envelopeBody(tok, secret, `{"message":"`+secret+`"}`),
		envelopeBody(tok+"x", "", `{"message":"`+secret+`"}`),
		`{"message":"` + secret + `"}`,
	} {
		hs.do(req{method: http.MethodPost, target: "/in/bakeries/popover", header: sub, body: b, remote: "127.0.0.1:1"})
	}
	hs.do(req{target: "/t/bak%0aeries", header: xff, remote: "127.0.0.1:1"})
	hs.do(req{method: http.MethodPost, target: "/in/bakeries/x%0Alevel=ERROR", header: sub, remote: "127.0.0.1:1"})
	hs.do(req{target: "/s/evil%0Asite.js"})
	logs := hs.logs.String()
	for _, banned := range []string{secret, tok, visitorIP, string(testKey), "127.0.0.1", "level=ERROR", "evil"} {
		if strings.Contains(logs, banned) {
			t.Errorf("logs contain %q:\n%s", banned, logs)
		}
	}
	if !strings.Contains(logs, "site=invalid") || !strings.Contains(logs, "module=invalid") || !strings.Contains(logs, "reason=token") {
		t.Errorf("expected rejection log lines:\n%s", logs)
	}
}

// TestRejectionsAreLogged checks that every public rejection, including
// method and route rejections, logs one line with its reason and only
// validated names.
func TestRejectionsAreLogged(t *testing.T) {
	cases := []struct {
		r    req
		want string
	}{
		{req{method: http.MethodPost, target: "/t/bakeries"}, "route=t site=bakeries reason=method_not_allowed"},
		{req{method: http.MethodHead, target: "/t/bak%0aeries"}, "route=t site=invalid reason=method_not_allowed"},
		{req{method: http.MethodGet, target: "/in/bakeries/popover"}, "route=in site=bakeries reason=method_not_allowed module=popover"},
		{req{method: http.MethodOptions, target: "/in/x%0Alevel=ERROR/y%0A"}, "route=in site=invalid reason=method_not_allowed module=invalid"},
		{req{method: http.MethodPost, target: "/s/bakeries.js"}, "route=script site=bakeries reason=method_not_allowed"},
		{req{method: http.MethodDelete, target: "/s/evil%0Asite.js"}, "route=script site=invalid reason=method_not_allowed"},
		{req{method: http.MethodPost, target: "/healthz"}, "route=healthz reason=method_not_allowed"},
		{req{target: "/debug/pprof/"}, "route=other reason=not_found"},
		{req{target: "/x%0Alevel=ERROR"}, "route=other reason=not_found"},
		{req{target: "/s/../x.js"}, "route=other reason=not_found"},
		{req{target: "//healthz"}, "route=other reason=not_found"},
		{req{target: "/s/printshops.js"}, "route=script site=printshops reason=not_found"},
	}
	for _, c := range cases {
		hs := newHarness(t, antispam.ClientIP{})
		hs.do(c.r)
		logs := hs.logs.String()
		if strings.Count(logs, "\n") != 1 || !strings.Contains(logs, "msg=rejected "+c.want+"\n") {
			t.Errorf("%s %s logged %q, want %q", c.r.method, c.r.target, logs, c.want)
		}
		for _, banned := range []string{"level=ERROR", "evil", "pprof"} {
			if strings.Contains(logs, banned) {
				t.Errorf("%s %s log holds %q: %q", c.r.method, c.r.target, banned, logs)
			}
		}
	}
}

func TestPanicGivesFixedBody(t *testing.T) {
	var logs bytes.Buffer
	h := wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		panic("boom at /var/lib/js-server/secret.db")
	}), slog.New(slog.NewTextHandler(&logs, nil)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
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

func TestBuildSitesETag(t *testing.T) {
	popover := modules.Module{Name: "popover", Source: []byte("a();")}
	banner := modules.Module{Name: "banner", Source: []byte("b(); // no newline")}
	base := BuildSites([]store.Site{{Name: "printshops"}}, []modules.Module{banner, popover})["printshops"]
	enabled := BuildSites([]store.Site{{Name: "printshops", Modules: []string{"banner", "popover"}}},
		[]modules.Module{banner, popover})["printshops"]
	again := BuildSites([]store.Site{{Name: "printshops", Modules: []string{"popover", "banner"}}},
		[]modules.Module{popover, banner})["printshops"]
	edited := BuildSites([]store.Site{{Name: "printshops", Modules: []string{"banner", "popover"}}},
		[]modules.Module{banner, {Name: "popover", Source: []byte("a(2);")}})["printshops"]
	if base.ETag == enabled.ETag || enabled.ETag != again.ETag || edited.ETag == enabled.ETag {
		t.Errorf("ETags: base %s enabled %s again %s edited %s", base.ETag, enabled.ETag, again.ETag, edited.ETag)
	}
	if !bytes.Equal(enabled.Script, again.Script) || bytes.Index(enabled.Script, []byte("banner")) > bytes.Index(enabled.Script, []byte("popover")) {
		t.Errorf("modules not in name order:\n%s", enabled.Script)
	}
	if !bytes.Contains(enabled.Script, []byte("b(); // no newline\n})(jss(\"banner\"));\n")) {
		t.Errorf("trailing comment can swallow the wrapper:\n%s", enabled.Script)
	}
	if got := BuildSites([]store.Site{{Name: "bad\nname"}, {Name: "Bakeries"}}, nil); len(got) != 0 {
		t.Errorf("invalid site names built: %v", got)
	}
}
