// Package plugin defines the language plugin contract and the registry
// plugins add themselves to from an init function.
package plugin

import (
	"fmt"
	"sort"
	"sync"
)

// Options are the settings of laconic.json that a plugin acts on.
type Options struct {
	// ShortNames asks for identifiers to be written in a shorter form, the
	// most used ones shortest.
	ShortNames bool
	// KeepLines asks for copies that keep the lines of the source, with
	// their indentation and spacing: a copy is then the file without its
	// comments and blank lines. An agent asks for a part of a file as a
	// count of lines, and a line of such a copy holds what a line of the
	// file holds.
	KeepLines bool
}

// Plugin minifies source files of one language and restores them.
//
// Restore(Minify(src)) must return src byte for byte; the mirror checks it
// for every file and serves a file unchanged when it does not hold.
type Plugin interface {
	// Name is the identifier used in laconic.json, such as "go".
	Name() string
	// Match reports whether the plugin handles the slash-separated,
	// repository-relative path.
	Match(rel string) bool
	// Minify returns a compact form of src with the same meaning, and the
	// table that turns it back into src. prev is the table of the copy
	// this one replaces, or nil; choices recorded there, such as short
	// names, are kept, so that a copy changes only where its original did.
	Minify(src, prev []byte, opt Options) (min, table []byte, err error)
	// Restore rebuilds the original from an unedited minified copy.
	Restore(min, table []byte) ([]byte, error)
	// Merge carries the edits made to a minified copy into the original it
	// was made from. table is the one Minify returned with that copy.
	// Everything the edit did not touch comes back as it was in orig,
	// including what Minify left out.
	Merge(orig, edited, table []byte) ([]byte, error)
}

// Formatter is a Plugin that can lay out source written without care for
// layout, such as a new file an agent wrote in the compact style.
type Formatter interface {
	Format(src []byte) ([]byte, error)
}

// Retabler is a Plugin that can keep a copy as it was edited. After an edit
// is merged, the copy would be made again from the new original, and the
// agent that wrote the edit would hold text the file no longer has.
type Retabler interface {
	// Retable returns the table that turns min, which need not be in
	// minified form, into src. It fails unless the two hold the same
	// code. prev is the table min had before.
	Retable(min, src, prev []byte) (table []byte, err error)
}

// Liner is a Plugin that can say where a line of an original is in a copy
// of it. Compilers and tests name places by the lines of the real file; an
// agent has the copy.
type Liner interface {
	// Lines returns, for each given line of src, counted from 1, the
	// line of min that holds the same code, or 0 if there is none. min
	// may be a copy in any layout; it fails unless the two hold the same
	// code.
	Lines(src, min []byte, lines []int) ([]int, error)
}

// Patterned is a Plugin that can name the files it takes by pattern, for a
// tool that is told in patterns which files are meant: "*.go".
type Patterned interface {
	Patterns() []string
}

// Outliner is a Plugin that can say what a copy declares, and where each
// declaration begins and ends. An agent asks for a file in lines; one that
// knows where a function ends reads that function, and not a guess at it.
type Outliner interface {
	// Outline returns the declarations of min in the order they are
	// written. min may be a copy in any layout. It fails for text the
	// plugin cannot read as source.
	Outline(min []byte) ([]Decl, error)
}

// Decl is one declaration of a copy, or a part of one.
type Decl struct {
	// First and Last are the lines it begins and ends on, counted from 1.
	First, Last int
	// Head names it on one line: a function without its body, a type
	// without its fields. For a declaration of one line it is that line.
	Head string
	// Inner marks a part of the declaration before it, such as a case of
	// a switch in a long function.
	Inner bool
}

// Searcher is a Plugin whose copies are spelled differently from the source,
// so that a search pattern written for the source has to be adapted to find
// the same code in a copy.
type Searcher interface {
	// SearchPattern returns the regular expression to search copies with
	// in place of pattern. What pattern matches in a source file, the
	// result matches in the copy of that file.
	SearchPattern(pattern string) string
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
