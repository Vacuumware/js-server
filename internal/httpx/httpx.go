// Package httpx holds small HTTP helpers shared by both listeners.
package httpx

import "path"

// CleanPath reports whether p is an absolute, already clean URL path (no
// "." or ".." elements, no repeated slashes). Unclean paths are answered
// with 404 instead of http.ServeMux's redirect, so every response keeps the
// listener's fixed format and no path is ever resolved.
func CleanPath(p string) bool {
	if p == "" || p[0] != '/' {
		return false
	}
	clean := path.Clean(p)
	if p[len(p)-1] == '/' && clean != "/" {
		clean += "/"
	}
	return clean == p
}
