// Package plugin defines the language plugin contract and the registry
// plugins add themselves to from an init function.
package plugin

import (
	"fmt"
	"sort"
	"sync"
)

// Plugin minifies source files of one language and restores them.
//
// Restore(Minify(src)) must equal src for a file to be mirrored; files where
// it does not are served unchanged.
type Plugin interface {
	// Name is the identifier used in laconic.json, such as "go".
	Name() string
	// Match reports whether the plugin handles the slash-separated,
	// repository-relative path.
	Match(rel string) bool
	// Minify returns a compact form of src with the same meaning.
	Minify(src []byte) ([]byte, error)
	// Restore returns the normally formatted form of minified source.
	Restore(min []byte) ([]byte, error)
}

var (
	mu       sync.RWMutex
	registry = map[string]Plugin{}
)

// Register adds p to the registry. It panics on a duplicate name.
func Register(p Plugin) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := registry[p.Name()]; dup {
		panic(fmt.Sprintf("laconic: plugin %q registered twice", p.Name()))
	}
	registry[p.Name()] = p
}

// Get returns the plugin registered under name.
func Get(name string) (Plugin, bool) {
	mu.RLock()
	defer mu.RUnlock()
	p, ok := registry[name]
	return p, ok
}

// Names returns the registered plugin names, sorted.
func Names() []string {
	mu.RLock()
	defer mu.RUnlock()
	names := make([]string, 0, len(registry))
	for n := range registry {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
