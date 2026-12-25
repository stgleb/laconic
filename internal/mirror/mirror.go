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
}

// Entry is what is known about one source file.
type Entry struct {
	Plugin     string `json:"plugin"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	OrigHash   string `json:"origHash"`
	MirrorHash string `json:"mirrorHash,omitempty"`
	OrigBytes  int    `json:"origBytes"`
	MinBytes   int    `json:"minBytes,omitempty"`
}

// Repo is a repository with a laconic mirror.
type Repo struct {
	Root    string
	Plugins []plugin.Plugin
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
// original is minified again, and an edited mirror copy is restored into its
// unchanged original. It returns how many files it had to process again.
func (r *Repo) Sync() (changed int, err error) {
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
		if e := r.Files[rel]; e != nil && e.Plugin == p.Name() && e.OrigHash == hash(src) {
			if r.mirrorCurrent(rel, e) {
				continue
			}
			// Only the mirror copy changed: it was edited, so carry the
			// edit back into the original.
			if restored, ok := r.restore(p, rel); ok {
				src = restored
				r.Restored = append(r.Restored, rel)
			}
		}
		e, err := r.build(p, rel, src)
		if err != nil {
			return changed, err
		}
		r.Files[rel] = e
		changed++
	}
	for rel := range r.Files {
		if !seen[rel] {
			os.Remove(r.MirrorPath(rel))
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

// restore writes the edited mirror copy of rel back to the original in
// normal formatting. A copy that cannot be restored is set aside under
// .laconic/rejected and the mirror is rebuilt from the original.
func (r *Repo) restore(p plugin.Plugin, rel string) ([]byte, bool) {
	min, err := os.ReadFile(r.MirrorPath(rel))
	if err != nil {
		return nil, false
	}
	back, err := p.Restore(min)
	if err == nil {
		err = writeAtomic(filepath.Join(r.Root, filepath.FromSlash(rel)), back)
	}
	if err != nil {
		rejected := filepath.Join(r.Root, Dir, "rejected", filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(rejected), 0o755)
		os.WriteFile(rejected, min, 0o644)
		r.Warnings = append(r.Warnings, fmt.Sprintf("%s: edited mirror copy not applied (%v); kept in %s", rel, err, filepath.Join(Dir, "rejected", rel)))
		return nil, false
	}
	return back, true
}

func (r *Repo) mirrorCurrent(rel string, e *Entry) bool {
	if e.Status != Mirrored {
		return true
	}
	min, err := os.ReadFile(r.MirrorPath(rel))
	return err == nil && hash(min) == e.MirrorHash
}

// build minifies src and writes its mirror copy if it round-trips.
func (r *Repo) build(p plugin.Plugin, rel string, src []byte) (*Entry, error) {
	e := &Entry{Plugin: p.Name(), Status: Passthrough, OrigHash: hash(src), OrigBytes: len(src)}
	min, err := p.Minify(src)
	if err != nil {
		e.Reason = "minify: " + err.Error()
	} else if back, err := p.Restore(min); err != nil {
		e.Reason = "restore: " + err.Error()
	} else if !bytes.Equal(back, src) {
		e.Reason = "does not round-trip (not in standard formatting?)"
	}
	path := r.MirrorPath(rel)
	if e.Reason != "" {
		os.Remove(path)
		return e, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if err := writeAtomic(path, min); err != nil {
		return nil, err
	}
	e.Status, e.MirrorHash, e.MinBytes = Mirrored, hash(min), len(min)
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
		if err != nil || p == nil {
			bad = append(bad, rel+": mirror copy missing")
		} else if back, err := p.Restore(min); err != nil || !bytes.Equal(back, src) {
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
