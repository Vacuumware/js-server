package public

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/Vacuumware/js-server/internal/modules"
	"github.com/Vacuumware/js-server/internal/names"
	"github.com/Vacuumware/js-server/internal/store"
)

// Site is the cached, derived state of one site.
type Site struct {
	Origins map[string]bool
	// Modules are the modules both enabled for the site and loaded.
	Modules map[string]bool
	Script  []byte
	ETag    string
}

// BuildSites derives every site's allowlist, script, and ETag from a
// database snapshot and the loaded modules. Sites with names that fail the
// name rule (only possible by editing the database directly) are left out,
// so a site name always is safe to embed in a script.
func BuildSites(sites []store.Site, loaded []modules.Module) map[string]*Site {
	byName := make(map[string]modules.Module, len(loaded))
	for _, m := range loaded {
		byName[m.Name] = m
	}
	out := make(map[string]*Site, len(sites))
	for _, s := range sites {
		if !names.Valid(s.Name) {
			continue
		}
		site := &Site{Origins: map[string]bool{}, Modules: map[string]bool{}}
		for _, o := range s.Origins {
			site.Origins[o] = true
		}
		var mods []modules.Module
		for _, name := range s.Modules {
			if m, ok := byName[name]; ok {
				site.Modules[name] = true
				mods = append(mods, m)
			}
		}
		sort.Slice(mods, func(i, j int) bool { return mods[i].Name < mods[j].Name })
		site.Script = modules.Assemble(s.Name, mods)
		site.ETag = modules.ETag(site.Script)
		out[s.Name] = site
	}
	return out
}

// Digest summarises sites, origins, enabled modules, and ETags, so a caller
// can tell whether a rebuild changed anything.
func Digest(sites map[string]*Site) string {
	keys := make([]string, 0, len(sites))
	for name := range sites {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, name := range keys {
		s := sites[name]
		h.Write([]byte(name + "\x00" + s.ETag + "\x00" + strings.Join(sortedKeys(s.Origins), "\x00") + "\x01"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
