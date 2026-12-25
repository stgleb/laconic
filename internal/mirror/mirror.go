// Package mirror keeps the minified copies of a repository's source files
// under .laconic/mirror and the state that says which copies are current.
package mirror

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/stgleb/laconic/plugin"
)

const (
	Dir        = ".laconic"
	ConfigFile = "laconic.json"

	Mirrored    = "mirrored"
	Passthrough = "passthrough"
)

// Config is laconic.json at the repository root.
type Config struct {
	Plugins []string `json:"plugins"`
	// ShortNames turns on shorter identifiers in mirror copies.
	ShortNames bool `json:"shortNames,omitempty"`
}

// Entry is what is known about one source file.
type Entry struct {
	Plugin     string `json:"plugin"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	OrigHash   string `json:"origHash"`
	MirrorHash string `json:"mirrorHash,omitempty"`
	MapHash    string `json:"mapHash,omitempty"`
	OrigBytes  int    `json:"origBytes"`
	MinBytes   int    `json:"minBytes,omitempty"`
}

// Repo is a repository with a laconic mirror.
type Repo struct {
	Root    string
	Plugins []plugin.Plugin
	Options plugin.Options
	Files   map[string]*Entry // keyed by slash-separated relative path

	// Set by Sync.
	Restored []string // originals rewritten from an edited mirror copy
	Warnings []string
}

// Root returns the git top level containing dir, or dir itself outside git.
func Root(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	out, err := exec.Command("git", "-C", abs, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return abs, nil
	}
	return strings.TrimSpace(string(out)), nil
}

// Open loads the config and state of the repository at root. With create, a
// missing laconic.json is written enabling every registered plugin.
func Open(root string, create bool) (*Repo, error) {
	r := &Repo{Root: root, Files: map[string]*Entry{}}
	var cfg Config
	data, err := os.ReadFile(filepath.Join(root, ConfigFile))
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &cfg); err != nil {
			return nil, fmt.Errorf("%s: %w", ConfigFile, err)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	case !create:
		return nil, fmt.Errorf("no %s in %s: run `laconic init` first", ConfigFile, root)
	default:
		cfg.Plugins = plugin.Names()
		if err := writeJSON(filepath.Join(root, ConfigFile), cfg); err != nil {
			return nil, err
		}
	}
	r.Options = plugin.Options{ShortNames: cfg.ShortNames}
	for _, name := range cfg.Plugins {
		p, ok := plugin.Get(name)
		if !ok {
			return nil, fmt.Errorf("%s: unknown plugin %q (have %v)", ConfigFile, name, plugin.Names())
		}
		r.Plugins = append(r.Plugins, p)
	}
	data, err = os.ReadFile(r.statePath())
	if err == nil {
		if err := json.Unmarshal(data, &r.Files); err != nil {
			return nil, fmt.Errorf("state: %w", err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return r, nil
}

func (r *Repo) statePath() string { return filepath.Join(r.Root, Dir, "state.json") }

// MapPath is where the restore table of rel lives.
func (r *Repo) MapPath(rel string) string {
	// The suffix keeps tools that walk the tree for source files, such as
	// gofmt, from reading a binary table as one.
	return filepath.Join(r.Root, Dir, "map", filepath.FromSlash(rel)+".map")
}

// MirrorPath is where the minified copy of rel lives.
func (r *Repo) MirrorPath(rel string) string {
	return filepath.Join(r.Root, Dir, "mirror", filepath.FromSlash(rel))
}

func (r *Repo) pluginFor(rel string) plugin.Plugin {
	for _, p := range r.Plugins {
		if p.Match(rel) {
			return p
		}
	}
	return nil
}

// list returns the repository's files: tracked and untracked-but-not-ignored
// in git, everything outside git. The mirror folder is never included.
func (r *Repo) list() ([]string, error) {
	var rels []string
	out, err := exec.Command("git", "-C", r.Root, "ls-files", "-co", "--exclude-standard", "-z").Output()
	if err == nil {
		rels = strings.Split(strings.TrimRight(string(out), "\x00"), "\x00")
	} else {
		err = filepath.WalkDir(r.Root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == ".git" || d.Name() == Dir) {
				return filepath.SkipDir
			}
			if d.Type().IsRegular() {
				rel, _ := filepath.Rel(r.Root, path)
				rels = append(rels, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	keep := rels[:0]
	for _, rel := range rels {
		if rel != "" && !strings.HasPrefix(rel, Dir+"/") {
			keep = append(keep, rel)
		}
	}
	sort.Strings(keep)
	return keep, nil
}

// Sync brings mirror and originals in line and saves the state: a changed
// original is minified again, and an edit of a mirror copy is merged into
// its unchanged original. It returns how many files it had to process again.
func (r *Repo) Sync() (changed int, err error) { return r.sync(false) }

// Rebuild is Sync, except that every mirror copy is made again from nothing,
// even when its original is unchanged. Use it after the minifier or the
// settings changed.
func (r *Repo) Rebuild() (changed int, err error) { return r.sync(true) }

func (r *Repo) sync(all bool) (changed int, err error) {
	rels, err := r.list()
	if err != nil {
		return 0, err
	}
	seen := map[string]bool{}
	r.Restored, r.Warnings = nil, nil
	for _, rel := range rels {
		p := r.pluginFor(rel)
		if p == nil {
			continue
		}
		src, err := os.ReadFile(filepath.Join(r.Root, filepath.FromSlash(rel)))
		if err != nil {
			continue // listed by git but gone from disk
		}
		seen[rel] = true
		e := r.Files[rel]
		known := e != nil && e.Plugin == p.Name()
		origSame := known && e.OrigHash == hash(src)
		var edited, table []byte
		current := true
		if known {
			edited, table, current = r.copyState(rel, e)
		}
		switch {
		case origSame && current && !all:
			continue
		case edited == nil:
		case !origSame:
			r.reject(rel, edited, "its original changed too; the original was kept")
		case table == nil:
			// The table says what the copy left out and which names it
			// shortened; an edit cannot be read back without it.
			r.reject(rel, edited, "its restore table is missing or changed")
		default:
			// Only the mirror copy changed: it was edited, so carry
			// the edit back into the original.
			if merged, ok := r.merge(p, rel, src, edited, table); ok {
				src = merged
				r.Restored = append(r.Restored, rel)
			}
		}
		if all {
			table = nil
		}
		e, err = r.build(p, rel, src, table)
		if err != nil {
			return changed, err
		}
		r.Files[rel] = e
		changed++
	}
	for rel := range r.Files {
		if !seen[rel] {
			os.Remove(r.MirrorPath(rel))
			os.Remove(r.MapPath(rel))
			delete(r.Files, rel)
			changed++
		}
	}
	if err := os.MkdirAll(filepath.Join(r.Root, Dir), 0o755); err != nil {
		return changed, err
	}
	if err := os.WriteFile(filepath.Join(r.Root, Dir, ".gitignore"), []byte("*\n"), 0o644); err != nil {
		return changed, err
	}
	return changed, writeJSON(r.statePath(), r.Files)
}

// merge carries the edit made to the mirror copy of rel into its original,
// whose current content is src. An edit that cannot be merged is set aside.
func (r *Repo) merge(p plugin.Plugin, rel string, src, edited, table []byte) ([]byte, bool) {
	merged, err := p.Merge(src, edited, table)
	if err == nil {
		err = writeAtomic(filepath.Join(r.Root, filepath.FromSlash(rel)), merged)
	}
	if err != nil {
		r.reject(rel, edited, err.Error())
		return nil, false
	}
	return merged, true
}

// reject saves the edited mirror copy of rel under .laconic/rejected and
// warns.
func (r *Repo) reject(rel string, edited []byte, why string) {
	kept := filepath.Join(Dir, "rejected", filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(filepath.Join(r.Root, kept)), 0o755)
	os.WriteFile(filepath.Join(r.Root, kept), edited, 0o644)
	r.Warnings = append(r.Warnings, fmt.Sprintf("%s: edited mirror copy not applied (%s); saved as %s", rel, why, kept))
}

// copyState reports what became of the mirror copy of rel since the last
// sync: edited is the copy if its content changed, table is its restore
// table if that is still the one recorded, and current says that both are
// as they were left.
func (r *Repo) copyState(rel string, e *Entry) (edited, table []byte, current bool) {
	if e.Status != Mirrored {
		return nil, nil, true
	}
	min, err := os.ReadFile(r.MirrorPath(rel))
	current = err == nil && hash(min) == e.MirrorHash
	if err == nil && !current {
		edited = min
	}
	if t, err := os.ReadFile(r.MapPath(rel)); err == nil && hash(t) == e.MapHash {
		table = t
	}
	return edited, table, current && table != nil
}

// build minifies src and writes its mirror copy and restore table, after
// checking that the two give src back exactly. prev is the table of the copy
// being replaced, if there is one to carry choices over from.
func (r *Repo) build(p plugin.Plugin, rel string, src, prev []byte) (*Entry, error) {
	e := &Entry{Plugin: p.Name(), Status: Passthrough, OrigHash: hash(src), OrigBytes: len(src)}
	min, table, err := p.Minify(src, prev, r.Options)
	if err != nil {
		e.Reason = "minify: " + err.Error()
	} else if back, err := p.Restore(min, table); err != nil {
		e.Reason = "restore: " + err.Error()
	} else if !bytes.Equal(back, src) {
		e.Reason = "restore does not give the original back"
	}
	if e.Reason != "" {
		os.Remove(r.MirrorPath(rel))
		os.Remove(r.MapPath(rel))
		return e, nil
	}
	for path, data := range map[string][]byte{r.MirrorPath(rel): min, r.MapPath(rel): table} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		if err := writeAtomic(path, data); err != nil {
			return nil, err
		}
	}
	e.Status, e.MirrorHash, e.MapHash, e.MinBytes = Mirrored, hash(min), hash(table), len(min)
	return e, nil
}

// Verify checks that every mirrored file restores to its current original
// and returns a description of each one that does not.
func (r *Repo) Verify() []string {
	var bad []string
	for _, rel := range r.Sorted() {
		e := r.Files[rel]
		src, err := os.ReadFile(filepath.Join(r.Root, filepath.FromSlash(rel)))
		if err != nil {
			bad = append(bad, rel+": original missing")
			continue
		}
		if hash(src) != e.OrigHash {
			bad = append(bad, rel+": original changed since last sync")
			continue
		}
		if e.Status != Mirrored {
			continue
		}
		p, _ := plugin.Get(e.Plugin)
		min, err := os.ReadFile(r.MirrorPath(rel))
		table, err2 := os.ReadFile(r.MapPath(rel))
		if err != nil || err2 != nil || p == nil {
			bad = append(bad, rel+": mirror copy or restore table missing")
		} else if back, err := p.Restore(min, table); err != nil || !bytes.Equal(back, src) {
			bad = append(bad, rel+": mirror copy does not restore to the original")
		}
	}
	return bad
}

// Sorted returns the known file paths in order.
func (r *Repo) Sorted() []string {
	rels := make([]string, 0, len(r.Files))
	for rel := range r.Files {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	return rels
}

func hash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(data, '\n'))
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}
