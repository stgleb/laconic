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
	"time"

	"github.com/stgleb/laconic/plugin"
)

const (
	Dir        = ".laconic"
	ConfigFile = "laconic.json"

	Mirrored    = "mirrored"
	Passthrough = "passthrough"
)

// CopyExt ends the name of every file laconic writes in place of a source
// file: a mirror copy, and an edit of one that was set aside. A tool that
// walks the tree for source files goes by the name, and so takes none of
// these for its own. Named as their originals are, the copies were laid out
// anew by a plain gofmt -w ., and the text an agent had read was gone from
// the file it went on to edit.
const CopyExt = ".lc"

// Config is laconic.json at the repository root.
type Config struct {
	Plugins []string `json:"plugins"`
	// ShortNames turns on shorter identifiers in mirror copies.
	ShortNames bool `json:"shortNames,omitempty"`
	// KeepLines makes a mirror copy the file without its comments and
	// blank lines, on the lines of the source. LACONIC_KEEP_LINES=1 in the
	// environment asks for the same where there is no laconic.json to say
	// so, as in a session that the plugin's hooks set up.
	KeepLines bool `json:"keepLines,omitempty"`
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
	// Loose marks a copy kept as an edit left it, not in minified form.
	Loose bool `json:"loose,omitempty"`
}

// Repo is a repository with a laconic mirror.
type Repo struct {
	Root    string
	Plugins []plugin.Plugin
	Options plugin.Options
	Files   map[string]*Entry // keyed by slash-separated relative path

	// KeepEdits leaves a copy as it stands when it still holds the code
	// of its original: after its edit was merged, or after the original
	// was only laid out anew. An agent goes on editing the text it wrote.
	// Without it such copies are made again, in minified form.
	KeepEdits bool

	// Written names a file the agent has just written whole, at its own
	// path. With KeepEdits, if the file is new, its copy is the file as
	// written: that is the text the agent knows it by.
	Written string

	adopted map[string]bool // originals Adopt made from a copy

	// Set by Sync.
	Restored []string          // originals rewritten from an edited mirror copy
	Rejected map[string]string // edited copies that were not applied, and why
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
// missing laconic.json is written enabling every registered plugin. Without,
// a repository that has neither laconic.json nor a mirror is an error.
func Open(root string, create bool) (*Repo, error) {
	return open(root, create, false)
}

// OpenDefault is Open for a repository that may never have been set up:
// without a laconic.json the defaults apply, and none is written.
func OpenDefault(root string) (*Repo, error) {
	return open(root, false, true)
}

func open(root string, create, anyway bool) (*Repo, error) {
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
	case create:
		cfg.Plugins = plugin.Names()
		if err := writeJSON(filepath.Join(root, ConfigFile), cfg); err != nil {
			return nil, err
		}
	default:
		// Set up without a laconic.json, as the agent hooks do.
		if _, err := os.Stat(r.statePath()); err != nil && !anyway {
			return nil, fmt.Errorf("no %s in %s: run `laconic init` first", ConfigFile, root)
		}
		cfg.Plugins = plugin.Names()
	}
	r.Options = plugin.Options{ShortNames: cfg.ShortNames, KeepLines: cfg.KeepLines || os.Getenv("LACONIC_KEEP_LINES") == "1"}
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

// format bumps when the minifier writes copies differently.
const format = 5

// stamp names what the copies in the mirror were made with: the minifier's
// format and the settings. Copies made under another stamp are made again.
func (r *Repo) stamp() string {
	names := make([]string, len(r.Plugins))
	for i, p := range r.Plugins {
		names[i] = p.Name()
	}
	return fmt.Sprintf("%d %s %+v\n", format, strings.Join(names, ","), r.Options)
}

func (r *Repo) stampPath() string { return filepath.Join(r.Root, Dir, "format") }

// Handles reports whether a plugin of the repository takes the file rel.
func (r *Repo) Handles(rel string) bool { return r.pluginFor(rel) != nil }

// Adopt makes an original of a mirror copy that has none: a new file that
// was written where the copies are. The plugin lays it out if it can. Adopt
// reports whether there was such a copy; Sync then makes its copy afresh.
func (r *Repo) Adopt(rel string) (bool, error) {
	orig := filepath.Join(r.Root, filepath.FromSlash(rel))
	p := r.pluginFor(rel)
	if _, err := os.Lstat(orig); err == nil || p == nil || r.Files[rel] != nil {
		return false, nil
	}
	data, err := os.ReadFile(r.MirrorPath(rel))
	if err != nil {
		return false, nil
	}
	if f, ok := p.(plugin.Formatter); ok {
		if laid, err := f.Format(data); err == nil {
			data = laid
		}
	}
	if err := os.MkdirAll(filepath.Dir(orig), 0o755); err != nil {
		return false, err
	}
	if r.adopted == nil {
		r.adopted = map[string]bool{}
	}
	r.adopted[rel] = true
	return true, writeAtomic(orig, data)
}

// HasSources reports whether the repository holds any file a plugin handles.
func (r *Repo) HasSources() (bool, error) {
	rels, err := r.list()
	if err != nil {
		return false, err
	}
	for _, rel := range rels {
		if r.pluginFor(rel) != nil {
			return true, nil
		}
	}
	return false, nil
}

const (
	lockStale = 2 * time.Minute // a lock this old was left by a process that died
	lockWait  = 3 * time.Minute
)

// Lock takes the lock of the repository at root, waiting while another
// laconic process holds it, and returns the function that lets go of it.
// Hold it from before Open until after Sync.
func Lock(root string) (unlock func(), err error) {
	path := filepath.Join(root, Dir, "lock")
	for start := time.Now(); ; time.Sleep(5 * time.Millisecond) {
		// Each time round: the last holder may have taken the folder along.
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		err := os.Mkdir(path, 0o755)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			return func() {
				os.Remove(path)
				os.Remove(filepath.Dir(path)) // if nothing was set up after all
			}, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) > lockStale {
			os.Remove(path)
		} else if time.Since(start) > lockWait {
			return nil, errors.New("another laconic process holds " + path)
		}
	}
}

// MapPath is where the restore table of rel lives.
func (r *Repo) MapPath(rel string) string {
	// The suffix keeps tools that walk the tree for source files, such as
	// gofmt, from reading a binary table as one.
	return filepath.Join(r.Root, Dir, "map", filepath.FromSlash(rel)+".map")
}

// MirrorPath is where the minified copy of rel lives.
func (r *Repo) MirrorPath(rel string) string {
	return filepath.Join(r.Root, Dir, "mirror", filepath.FromSlash(rel)) + CopyExt
}

func (r *Repo) pluginFor(rel string) plugin.Plugin {
	for _, p := range r.Plugins {
		if p.Match(rel) {
			return p
		}
	}
	return nil
}

// List returns the repository's files, source or not: tracked and
// untracked-but-not-ignored in git, everything outside git. The mirror
// folder is never included.
func (r *Repo) List() ([]string, error) { return r.list() }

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
	if made, _ := os.ReadFile(r.stampPath()); len(r.Files) > 0 && string(made) != r.stamp() {
		all = true // made by another version of the minifier, or under other settings
		r.takeOver()
	}
	seen := map[string]bool{}
	r.Restored, r.Rejected, r.Warnings = nil, map[string]string{}, nil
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
		keep := r.KeepEdits && !all && known && e.Status == Mirrored
		if r.KeepEdits && !all && !known {
			// A file the agent wrote a moment ago, here or at the
			// copy's path: the copy is, or becomes, what it wrote.
			keep = r.adopted[rel] || rel == r.Written && r.put(r.MirrorPath(rel), src) == nil
		}
		switch {
		case origSame && current && !all && (keep || !e.Loose):
			continue
		case edited == nil:
		case !origSame:
			r.reject(rel, edited, "its original changed too; the original was kept")
			keep = false
		case table == nil:
			// The table says what the copy left out and which names it
			// shortened; an edit cannot be read back without it.
			r.reject(rel, edited, "its restore table is missing or changed")
			keep = false
		default:
			// Only the mirror copy changed: it was edited, so carry
			// the edit back into the original.
			merged, ok := r.merge(p, rel, src, edited, table)
			if ok {
				src = merged
				r.Restored = append(r.Restored, rel)
			}
			keep = keep && ok
		}
		if all {
			table = nil
		}
		e = nil
		if keep {
			e = r.keep(p, rel, src, table)
		}
		if e == nil {
			if e, err = r.build(p, rel, src, table); err != nil {
				return changed, err
			}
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
	if err := os.MkdirAll(filepath.Join(r.Root, Dir, "mirror"), 0o755); err != nil {
		return changed, err
	}
	// Git ignores the folder whole. So would a search tool that honours
	// .gitignore, even when told to search the copies: the allow-list
	// opens them to a search that names the mirror, and a search of the
	// repository never gets as far as reading it.
	for name, text := range map[string]string{".gitignore": "*\n", "mirror/.ignore": "!*\n"} {
		if err := os.WriteFile(filepath.Join(r.Root, Dir, filepath.FromSlash(name)), []byte(text), 0o644); err != nil {
			return changed, err
		}
	}
	if err := os.WriteFile(r.stampPath(), []byte(r.stamp()), 0o644); err != nil {
		return changed, err
	}
	return changed, writeJSON(r.statePath(), r.Files)
}

// takeOver brings a mirror made by an earlier version to the names of this
// one. Copies were once named as their originals are: each gets its name, so
// that an edit of one that was not synced yet is still found and merged.
// Whatever else in the mirror is not named as a copy goes: a search of the
// mirror would show it next to the copy that took its place.
func (r *Repo) takeOver() {
	dir := filepath.Join(r.Root, Dir, "mirror")
	for rel, e := range r.Files {
		if e.Status != Mirrored {
			continue
		}
		was, now := filepath.Join(dir, filepath.FromSlash(rel)), r.MirrorPath(rel)
		if _, err := os.Lstat(now); err != nil {
			os.Rename(was, now)
		}
	}
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && d.Name() != ".ignore" && !strings.HasSuffix(path, CopyExt) {
			os.Remove(path)
		}
		return nil
	})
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
	kept := filepath.Join(Dir, "rejected", filepath.FromSlash(rel)) + CopyExt
	os.MkdirAll(filepath.Dir(filepath.Join(r.Root, kept)), 0o755)
	os.WriteFile(filepath.Join(r.Root, kept), edited, 0o644)
	if r.Rejected == nil {
		r.Rejected = map[string]string{}
	}
	r.Rejected[rel] = why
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

// put writes a file, making its folder first.
func (r *Repo) put(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeAtomic(path, data)
}

// keep leaves the mirror copy of rel as it is and writes the table that
// turns it into src. It returns nil if the copy does not hold the code of
// src, or the plugin cannot tell.
func (r *Repo) keep(p plugin.Plugin, rel string, src, prev []byte) (e *Entry) {
	k, ok := p.(plugin.Retabler)
	if !ok {
		return nil
	}
	// The original is written by now. A plugin that fails here must not
	// stop the sync before the state says so: the copy is made again.
	defer func() {
		if recover() != nil {
			e = nil
		}
	}()
	min, err := os.ReadFile(r.MirrorPath(rel))
	if err != nil {
		return nil
	}
	table, err := k.Retable(min, src, prev)
	if err != nil {
		return nil
	}
	if back, err := p.Restore(min, table); err != nil || !bytes.Equal(back, src) {
		return nil
	}
	if r.put(r.MapPath(rel), table) != nil {
		return nil
	}
	return &Entry{Plugin: p.Name(), Status: Mirrored, OrigHash: hash(src), MirrorHash: hash(min), MapHash: hash(table),
		OrigBytes: len(src), MinBytes: len(min), Loose: true}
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
