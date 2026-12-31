package httpx

import "testing"

func TestCleanPath(t *testing.T) {
	for _, p := range []string{"/", "/healthz", "/s/bakery.js", "/a/b/"} {
		if !CleanPath(p) {
			t.Errorf("CleanPath(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"", "healthz", "//", "/a//b", "/a/./b", "/a/../b", "/s/../x.js", "/..", "/a/."} {
		if CleanPath(p) {
			t.Errorf("CleanPath(%q) = true, want false", p)
		}
	}
}
