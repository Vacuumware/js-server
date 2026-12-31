package status

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // Africa/Johannesburg without relying on the host's zoneinfo

	"github.com/Vacuumware/js-server/internal/store"
)

const pageHost = "127.0.0.1:8081"

func sast(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Africa/Johannesburg")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// exampleReport has a loaded and a skipped module file, a site with no
// origins, and an enabled module that is not loaded.
func exampleReport() store.Report {
	return store.Report{
		Sites: []store.Site{
			{Name: "bakeries", Origins: []string{"https://bakeries.example", "https://www.bakeries.example"}, Modules: []string{"popover"}},
			{Name: "florists"},
			{Name: "printshops", Origins: []string{"https://printshops.example"}, Modules: []string{"legacy-notice", "popover"}},
		},
		Files: []store.ModuleFile{
			{File: "Report Old.js", Status: "bad_name"},
			{File: "popover.js", Status: "loaded", Bytes: 1842, SHA256: "059e6408c4a6aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
			{File: "report.js", Status: "loaded", Bytes: 3267, SHA256: "0776efa2d150bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
		},
		Reload: store.Reload{Requested: 1, Done: 1, LoadedAt: "2026-12-30T09:32:00.000Z"},
		Counts: map[string]store.SiteCount{"bakeries": {Today: 3, Total: 22}, "printshops": {Today: 0, Total: 19}},
		Total:  41,
		Newest: []store.Submission{
			{ID: 41, Site: "bakeries", Module: "popover", Origin: "https://bakeries.example",
				ReceivedAt: "2026-12-30T11:48:00.000Z", Data: `{"message":"Closed on Sundays","contact":"","n":3}`},
		},
	}
}

// cleanReport has no warnings and no load error.
func cleanReport() store.Report {
	r := exampleReport()
	r.Sites = []store.Site{{Name: "bakeries", Origins: []string{"https://bakeries.example"}, Modules: []string{"popover"}}}
	r.Files = r.Files[1:]
	return r
}

func testRuntime(t *testing.T, publicURL string) *Runtime {
	loc := sast(t)
	return &Runtime{
		StartedAt:  time.Date(2026, 12, 28, 7, 14, 0, 0, time.UTC),
		ModulesDir: "/etc/js-server/modules",
		PublicURL:  publicURL,
		Script: func(site string) (int, string, bool) {
			if site == "bakeries" {
				return 4562, `"df00a806633f0123456789abcdef0123456789abcdef0123456789abcdef0123"`, true
			}
			return 0, "", false
		},
		Now: func() time.Time { return time.Date(2026, 12, 30, 12, 0, 0, 0, loc) },
	}
}

func getPage(t *testing.T, src *fakeSource, rt *Runtime) (*http.Response, string) {
	t.Helper()
	rec := serve(NewHandler([]string{pageHost}, src, rt, discard()), http.MethodGet, "/", pageHost)
	return rec.Result(), rec.Body.String()
}

func TestPageHeadersAndSections(t *testing.T) {
	src := &fakeSource{report: exampleReport()}
	resp, body := getPage(t, src, testRuntime(t, "https://js.example.com"))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d %q", resp.StatusCode, body)
	}
	h := resp.Header
	for k, want := range map[string]string{
		"Content-Type":                 "text/html; charset=utf-8",
		"Content-Security-Policy":      "default-src 'none'; style-src 'self'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "no-referrer",
		"X-Content-Type-Options":       "nosniff",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Cache-Control":                "no-store",
	} {
		if got := h.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if h.Get("Set-Cookie") != "" {
		t.Error("page sets a cookie")
	}
	// Today starts at local midnight in the display time zone.
	if want := time.Date(2026, 12, 30, 0, 0, 0, 0, sast(t)); !src.since.Equal(want) || src.newest != 50 {
		t.Errorf("Report(since %v, newest %d), want %v, 50", src.since, src.newest, want)
	}
	for _, want := range []string{
		`<title>JS Server status</title>`,
		`<meta name="color-scheme" content="light dark">`,
		`<link rel="stylesheet" href="/style.css">`,
		`<header class="sb-navbar"><a class="sb-navbar__brand jss-brand" href="/">`,
		`<h2 class="sb-toast__title" id="warnings-title">3 warnings</h2>`,
		`Skipped module file <code>Report Old.js</code>: invalid file name (<code>bad_name</code>).`,
		`printshops has module <code>legacy-notice</code> switched on, but it is missing.`,
		`florists has no origins, so its forms cannot send submissions.`,
		`28 Dec 2026, 09:14 SAST`,
		`<time class="sb-mono" datetime="2026-12-30T09:32:00.000Z">30 Dec 2026, 11:32 SAST</time>`,
		`<span class="segment">etc</span>/<wbr><span class="segment">js-server</span>`,
		`<span class="segment">js-server.db</span>`,
		`<span class="sb-card__meta">41 total</span>`,
		`<tr><td>bakeries</td><td class="sb-cell--num sb-cell--mono">3</td><td class="sb-cell--num sb-cell--mono">22</td></tr>`,
		`<tr><td>florists</td><td class="sb-cell--num sb-cell--mono">0</td><td class="sb-cell--num sb-cell--mono">0</td></tr>`,
		`<code>https:/<wbr>/<wbr>bakeries.example</code>`,
		`No origins. Submissions are refused.`,
		`<code>popover</code><span class="sb-badge sb-badge--info">On</span>`,
		`<code>report</code><span class="sb-badge">Off</span>`,
		`<code>legacy-notice</code><span class="sb-badge sb-badge--attention">Missing</span>`,
		`<code>/s/bakeries.js</code>`,
		`4,562 bytes · df00a806633f</span>`,
		`Not served.`,
		`&lt;script src=&#34;https:/<wbr>/<wbr>js.example.com/<wbr>s/<wbr>bakeries.js&#34; defer&gt;&lt;/<wbr>script&gt;`,
		`1,842 bytes · SHA-256 059e6408c4a6</div>`,
		`Enabled for printshops; left out of its script.`,
		`<span class="sb-card__meta">1</span>`,
		`1 newest of 41 across all sites.`,
		`<span class="sb-card__meta">#41</span>`,
		`30 Dec 2026, 13:48 SAST`,
		`<span class="sb-tag">popover</span>`,
		`<div><dt>message</dt><dd>Closed on Sundays</dd></div>`,
		`<div><dt>contact</dt><dd><span class="muted">—</span></dd></div>`,
		`<div><dt>n</dt><dd>3</dd></div>`,
		`<a href="/export.jsonl">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	order := []string{`id="warnings-title"`, `>Overview<`, `>Sites<`, `>Modules<`, `>Submissions<`, `/export.jsonl`}
	last := -1
	for _, s := range order {
		i := strings.Index(body, s)
		if i <= last {
			t.Errorf("section %s out of order", s)
		}
		last = i
	}
	for _, banned := range []string{"<script", "<form", "<button", "<nav", "<iframe", "<img", "style=", "http://", "onload", "<input"} {
		if strings.Contains(body, banned) {
			t.Errorf("page contains %q", banned)
		}
	}
}

func TestPageEmbedPlaceholder(t *testing.T) {
	_, body := getPage(t, &fakeSource{report: exampleReport()}, testRuntime(t, ""))
	if !strings.Contains(body, `&lt;script src=&#34;https:/<wbr>/<wbr>PUBLIC-HOST/<wbr>s/<wbr>bakeries.js&#34; defer&gt;`) {
		t.Error("embed tag without --public-url does not use the placeholder")
	}
}

var (
	ringRE  = regexp.MustCompile(`<circle cx="32" cy="32" r="29" fill="none" stroke="#f08a24" stroke-width="6"/>`)
	bulbRE  = regexp.MustCompile(`<circle cx="32" cy="32" r="24" fill="(#[0-9a-f]{6})"/>`)
	labelRE = regexp.MustCompile(`JS Server <span class="jss-sr">([^<]*)</span></a></header>`)
	glyph   = `<path fill="#F6F3F2" transform="translate(32 32) scale(0.15) translate(-128 -128)" d="M100 26L196 26L196 184L150 230L106 230L60 184L60 150L92 150L92 198L164 198L164 58L100 58Z"/>`
)

func TestLampStates(t *testing.T) {
	failed := func(r store.Report) store.Report {
		r.Reload.Error = "modules_dir_unreadable"
		return r
	}
	for _, tc := range []struct {
		name   string
		report store.Report
		ring   bool
		bulb   string
		label  string
	}{
		{"all well", cleanReport(), false, "#2fbf5a", "running"},
		{"site without origins", func() store.Report {
			r := cleanReport()
			r.Sites = append(r.Sites, store.Site{Name: "florists"})
			return r
		}(), true, "#2fbf5a", "running, needs attention"},
		{"skipped file", func() store.Report {
			r := cleanReport()
			r.Files = append(r.Files, store.ModuleFile{File: "x.txt", Status: "bad_name"})
			return r
		}(), true, "#2fbf5a", "running, needs attention"},
		{"failed load", failed(cleanReport()), false, "#d94040", "error"},
		{"failed load and warnings", failed(exampleReport()), true, "#d94040", "error, needs attention"},
	} {
		_, body := getPage(t, &fakeSource{report: tc.report}, testRuntime(t, ""))
		if got := ringRE.MatchString(body); got != tc.ring {
			t.Errorf("%s: ring = %v, want %v", tc.name, got, tc.ring)
		}
		if m := bulbRE.FindStringSubmatch(body); m == nil || m[1] != tc.bulb {
			t.Errorf("%s: bulb = %v, want %s", tc.name, m, tc.bulb)
		}
		if m := labelRE.FindStringSubmatch(body); m == nil || m[1] != tc.label {
			t.Errorf("%s: label = %v, want %q", tc.name, m, tc.label)
		}
		if !strings.Contains(body, `<svg class="jss-lamp" viewBox="0 0 64 64" aria-hidden="true" focusable="false">`) || !strings.Contains(body, glyph+"</svg>") {
			t.Errorf("%s: lamp svg or glyph differs", tc.name)
		}
		if strings.Contains(body, "style=") || strings.Contains(body, "<animate") {
			t.Errorf("%s: lamp has a style attribute or animation", tc.name)
		}
		if strings.Contains(body, "warnings-title") != tc.ring {
			t.Errorf("%s: Warnings section shown = %v, want %v", tc.name, !tc.ring, tc.ring)
		}
	}
}

// TestPageNewestSubmissions renders 50 submissions in the given (descending)
// order with one label/value row per top-level key and the total count.
func TestPageNewestSubmissions(t *testing.T) {
	r := cleanReport()
	r.Total = 51
	r.Newest = nil
	for id := int64(51); id >= 2; id-- {
		r.Newest = append(r.Newest, store.Submission{ID: id, Site: "bakeries", Module: "popover",
			Origin: "https://bakeries.example", ReceivedAt: "2026-12-30T08:51:03.123Z",
			Data: fmt.Sprintf(`{"message":"note %d","path":"/menu"}`, id)})
	}
	_, body := getPage(t, &fakeSource{report: r}, testRuntime(t, ""))
	if n := strings.Count(body, `<article class="sb-card">`); n != 50 {
		t.Errorf("%d submissions shown, want 50", n)
	}
	if !strings.Contains(body, "50 newest of 51 across all sites.") {
		t.Error("count line missing")
	}
	if strings.Index(body, ">#51<") > strings.Index(body, ">#2<") || strings.Contains(body, ">#1<") {
		t.Error("submissions not newest first")
	}
	if n := strings.Count(body, "<dt>message</dt>"); n != 50 {
		t.Errorf("%d message rows, want 50", n)
	}
	if !strings.Contains(body, "<div><dt>message</dt><dd>note 51</dd></div><div><dt>path</dt><dd>/menu</dd></div>") {
		t.Error("label/value rows differ")
	}
}

func TestPageEscapesSubmissionData(t *testing.T) {
	r := cleanReport()
	r.Newest = []store.Submission{{ID: 7, Site: "bakeries", Module: "popover", Origin: "https://bakeries.example",
		ReceivedAt: "2026-12-30T08:51:03.123Z",
		Data: "{\"<script>alert(1)</script>\":\"<script>alert(2)</script>\"," +
			"\"k\u202e\":\"v\u202e\\u001b\u2028\\u007f\\u009b\"," +
			"\"nested\":{\"in\u202e\":[\"x\\u001b\",\"<b>\"]},\"empty\":{}}"}}
	_, body := getPage(t, &fakeSource{report: r}, testRuntime(t, ""))
	for _, want := range []string{
		`<dt>&lt;script&gt;alert(1)&lt;/script&gt;</dt><dd>&lt;script&gt;alert(2)&lt;/script&gt;</dd>`,
		`<dt>k\u202e</dt><dd>v\u202e\u001b\u2028\u007f\u009b</dd>`,
		`<dt>nested</dt><dd>{&#34;in\u202e&#34;:[&#34;x\u001b&#34;,&#34;&lt;b&gt;&#34;]}</dd>`,
		`<dt>empty</dt><dd>{}</dd>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	for _, raw := range []string{"<script>", "\u202e", "\x1b", "\u2028", "\x7f", "\u009b"} {
		if strings.Contains(body, raw) {
			t.Errorf("page contains raw %q", raw)
		}
	}
}

func TestPageEscapesStoredStrings(t *testing.T) {
	r := cleanReport()
	r.Sites[0].Origins = []string{"https://bakeries.example\u202e<i>"}
	r.Files = append(r.Files, store.ModuleFile{File: "a\x1b[31m<b>.js", Status: "bad_name"})
	r.Reload.Error = "x\u2028<y>"
	_, body := getPage(t, &fakeSource{report: r}, testRuntime(t, ""))
	for _, want := range []string{`bakeries.example\u202e&lt;i&gt;`, `a\u001b[31m&lt;b&gt;.js`, `x\u2028&lt;y&gt;`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	for _, raw := range []string{"\u202e", "\x1b", "\u2028", "<i>", "<b>", "<y>"} {
		if strings.Contains(body, raw) {
			t.Errorf("page contains raw %q", raw)
		}
	}
}

func TestPageFailuresGiveFixedBody(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	bad := cleanReport()
	bad.Newest = []store.Submission{{ID: 1, Data: `["not an object"]`}}
	for name, src := range map[string]*fakeSource{
		"sql error": {reportErr: errors.New("SQL logic error: no such table: submissions (/var/lib/js-server.db)")},
		"bad data":  {report: bad},
	} {
		rec := serve(NewHandler([]string{pageHost}, src, testRuntime(t, ""), log), http.MethodGet, "/", pageHost)
		if rec.Code != http.StatusInternalServerError || rec.Body.String() != "internal error\n" {
			t.Errorf("%s: = %d %q", name, rec.Code, rec.Body.String())
		}
		checkCommonHeaders(t, name, rec)
	}
	if !strings.Contains(logs.String(), "SQL logic error") {
		t.Errorf("error not logged: %s", logs.String())
	}
}

func TestStyleSheet(t *testing.T) {
	h := NewHandler([]string{pageHost}, &fakeSource{}, nil, discard())
	for _, m := range []string{http.MethodGet, http.MethodHead} {
		rec := serve(h, m, "/style.css", pageHost)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/css; charset=utf-8" {
			t.Errorf("%s /style.css = %d %q", m, rec.Code, rec.Header().Get("Content-Type"))
		}
		checkCommonHeaders(t, m+" /style.css", rec)
	}
	css := serve(h, http.MethodGet, "/style.css", pageHost).Body.String()
	if !strings.HasPrefix(css, "/*\nMIT License\n\nCopyright (c) 2026 Hans Christian v. Stockhausen\n\nPermission is hereby granted") ||
		!strings.Contains(css, "THE SOFTWARE IS PROVIDED \"AS IS\"") {
		t.Error("stylesheet does not start with the MIT notice")
	}
	for _, banned := range []string{"@import", "http:", "https:", "data:", "url("} {
		if strings.Contains(strings.ToLower(css), banned) {
			t.Errorf("stylesheet contains %q", banned)
		}
	}
	for _, want := range []string{"prefers-color-scheme: dark", ".jss-lamp{", ".jss-sr{", ".jss-brand{"} {
		if !strings.Contains(css, want) {
			t.Errorf("stylesheet lacks %q", want)
		}
	}
}

// TestPagePaths checks the request paths of / and /style.css: only the
// exact clean paths are served. As on every status route, the query string
// is not part of the path and is ignored, and routing uses the decoded path,
// so a percent-encoded unreserved character names the same path.
func TestPagePaths(t *testing.T) {
	h := NewHandler([]string{pageHost}, &fakeSource{report: cleanReport()}, testRuntime(t, ""), discard())
	for target, want := range map[string]int{
		"/":                 http.StatusOK,
		"/?x=1":             http.StatusOK,
		"/style.css":        http.StatusOK,
		"/style.css?v=2":    http.StatusOK,
		"//":                http.StatusNotFound,
		"/.":                http.StatusNotFound,
		"/./":               http.StatusNotFound,
		"/index.html":       http.StatusNotFound,
		"/style.css/":       http.StatusNotFound,
		"/style.css/x":      http.StatusNotFound,
		"/STYLE.CSS":        http.StatusNotFound,
		"/Style.css":        http.StatusNotFound,
		"/style.css.map":    http.StatusNotFound,
		"/style.cs":         http.StatusNotFound,
		"/x/../style.css":   http.StatusNotFound,
		"//style.css":       http.StatusNotFound,
		"/style.css%00":     http.StatusNotFound,
		"/style%2ecss":      http.StatusOK,
		"/%2f":              http.StatusNotFound,
		"/s/bakeries.js":    http.StatusNotFound,
		"/static/style.css": http.StatusNotFound,
	} {
		rec := serve(h, http.MethodGet, target, pageHost)
		if rec.Code != want {
			t.Errorf("GET %s = %d, want %d", target, rec.Code, want)
		}
		checkCommonHeaders(t, target, rec)
	}
}

func TestWriteText(t *testing.T) {
	r := exampleReport()
	r.Newest[0].Data = "{\"k\u202e\\u001b\":{\"n\u2028\":\"v\\u001b\u202e\u0085\\u007f\"},\"empty\":\"\"}"
	r.Sites[0].Origins = append(r.Sites[0].Origins, "https://x.example\x1b[2J")
	p, err := Build(r, "/var/lib/js-server/js-server.db", nil, sast(t))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := WriteText(&b, p); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"Warnings (3)\n",
		"  Skipped module file Report Old.js: invalid file name (bad_name)\n",
		"  printshops has module legacy-notice switched on, but it is missing.\n",
		"  florists has no origins, so its forms cannot send submissions.\n",
		"  Database:     /var/lib/js-server/js-server.db\n",
		"  Last reload:  30 Dec 2026, 11:32 SAST\n",
		"  Submissions:  41 total\n",
		"    bakeries: 3 today, 22 total\n",
		"    Origins:  https://bakeries.example, https://www.bakeries.example, https://x.example\\u001b[2J\n",
		"    Modules:  popover on, report off\n",
		"    Script:   /s/bakeries.js\n",
		"  Load error:   none\n",
		"  Loaded:   popover  1,842 bytes  sha256 059e6408c4a6\n",
		"  Missing:  legacy-notice  enabled for printshops\n",
		"  Skipped:  Report Old.js  invalid file name (bad_name)\n",
		"  #41  30 Dec 2026, 13:48 SAST  bakeries  popover  https://bakeries.example\n",
		"    k\\u202e\\u001b: {\"n\\u2028\":\"v\\u001b\\u202e\\u0085\\u007f\"}\n",
		"    empty: —\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q\n%s", want, out)
		}
	}
	for _, runtimeOnly := range []string{"Running", "Up since", "Modules dir", "bytes ·", "ETag", "<script", "PUBLIC-HOST", "Embed"} {
		if strings.Contains(out, runtimeOnly) {
			t.Errorf("text contains up-only %q", runtimeOnly)
		}
	}
	for _, raw := range []string{"\x1b", "\u202e", "\u2028", "\u0085", "\x7f"} {
		if strings.Contains(out, raw) {
			t.Errorf("text contains raw %q", raw)
		}
	}
}
