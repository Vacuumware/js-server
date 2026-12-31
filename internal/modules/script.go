package modules

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
)

//go:embed runtime.js
var runtimeJS []byte

// runtime is runtime.js without its final newline; Assemble always adds
// one, so the layout stays exact.
var runtime = bytes.TrimSuffix(runtimeJS, []byte("\n"))

// Assemble builds the script for site from mods, which must be sorted by
// name. site and every module name must already match the name rule, so
// they are safe inside the JavaScript string literals. A newline follows the
// runtime and each module source, so a trailing "//" comment cannot swallow
// the closing "})".
func Assemble(site string, mods []Module) []byte {
	var b bytes.Buffer
	b.WriteString("/* js-server: " + site + " */\n")
	b.WriteString("(function () {\n")
	b.WriteString(`var JSS_SITE = "` + site + "\";\n")
	b.Write(runtime)
	b.WriteString("\n")
	for _, m := range mods {
		b.WriteString("/* module: " + m.Name + " */\n")
		b.WriteString("(function (jss) {\n")
		b.Write(m.Source)
		b.WriteString("\n")
		b.WriteString(`})(jss("` + m.Name + "\"));\n")
	}
	b.WriteString("})();\n")
	return b.Bytes()
}

// ETag is the strong ETag of a script body: the quoted lowercase hex SHA-256.
func ETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}
