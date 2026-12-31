package status

import (
	"bytes"
	_ "embed"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// styleCSS is the vendored S-Bahn stylesheet (MIT, notice kept at the top)
// followed by the status page's own layout and lamp rules.
//
//go:embed style.css
var styleCSS []byte

//go:embed page.html
var pageHTML string

var pageTemplate = template.Must(template.New("page").Funcs(template.FuncMap{"wbr": wbr, "path": path}).Parse(pageHTML))

// contentSecurityPolicy allows only the same-origin stylesheet: no scripts,
// images, fonts, frames, or form posts.
const contentSecurityPolicy = "default-src 'none'; style-src 'self'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'"

// wbr HTML-escapes s and then adds a line-break opportunity after every
// slash, so long paths and URLs wrap at their separators on a phone.
func wbr(s string) template.HTML {
	return template.HTML(strings.ReplaceAll(template.HTMLEscapeString(s), "/", "/<wbr>"))
}

// path is like wbr for a file path, and also keeps each path segment in
// one piece where it fits on a line.
func path(s string) template.HTML {
	var b strings.Builder
	for i, seg := range strings.Split(s, "/") {
		if i > 0 {
			b.WriteString("/<wbr>")
		}
		if seg != "" {
			b.WriteString(`<span class="segment">` + template.HTMLEscapeString(seg) + "</span>")
		}
	}
	return template.HTML(b.String())
}

// servePage renders the whole page before writing, so a failure is a clean
// 500 with the fixed body.
func servePage(w http.ResponseWriter, r *http.Request, src Source, rt *Runtime, log *slog.Logger) {
	now := time.Now
	if rt != nil && rt.Now != nil {
		now = rt.Now
	}
	page, err := Load(r.Context(), src, rt, now())
	var buf bytes.Buffer
	if err == nil {
		err = pageTemplate.Execute(&buf, page)
	}
	if err != nil {
		log.Error("status page failed", "err", err)
		writeError(w, http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", contentSecurityPolicy)
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	w.Write(buf.Bytes())
}
