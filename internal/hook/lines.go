package hook

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/stgleb/laconic/internal/mirror"
	"github.com/stgleb/laconic/plugin"
)

// The lines a shell command names.
//
// A compiler, a test and a stack trace name a place by the line of the real
// file: mux.go:203. The agent has the copy, where that code is on line 76,
// and had to search for it by a name, one more call for every place. What a
// command printed now comes with a note that gives the copy's line for each
// place, whether the command passed or failed. A hook cannot change what a
// failed command printed, but it can add to it.

// place matches a file and a line as tools print them: a path, a colon, a
// number.
var place = regexp.MustCompile(`([^\s:"'()\[\]{}<>,;=]+):(\d+)`)

// maxPlaces is how many places a note names. A long log is not answered
// with a long note; the first ones are where an agent starts.
const maxPlaces = 10

// places returns the note for what a command printed, or nothing if it
// names no line of a mirrored file. cwd is where the command ran.
func places(root, cwd, text string) string {
	found := place.FindAllStringSubmatch(text, -1)
	if len(found) == 0 {
		return ""
	}
	if _, err := os.Stat(filepath.Join(root, mirror.Dir)); err != nil {
		return ""
	}
	r, err := mirror.OpenDefault(root)
	if err != nil {
		return ""
	}
	type at struct {
		rel  string
		line int
	}
	var named []at              // the places, in the order they are named
	asked := map[string][]int{} // the lines of each file among them
	seen := map[at]bool{}
	for _, f := range found {
		line, err := strconv.Atoi(f[2])
		if err != nil || line < 1 || !r.Handles(filepath.ToSlash(f[1])) {
			continue
		}
		if p := (at{resolve(r, cwd, f[1]), line}); p.rel != "" && !seen[p] {
			seen[p] = true
			named = append(named, p)
			asked[p.rel] = append(asked[p.rel], line)
		}
	}
	if len(named) == 0 {
		return ""
	}
	// The command may have changed the files it names: the copies the
	// note speaks of are the ones there are now.
	if r, _, err = sync(root, "", true); r == nil || err != nil {
		return ""
	}
	in := map[at]int{} // the line of the copy for each place
	for rel, lines := range asked {
		e := r.Files[rel]
		if e == nil || e.Status != mirror.Mirrored {
			continue
		}
		p, _ := plugin.Get(e.Plugin)
		liner, ok := p.(plugin.Liner)
		src, err1 := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		min, err2 := os.ReadFile(r.MirrorPath(rel))
		if !ok || err1 != nil || err2 != nil {
			continue
		}
		if got, err := liner.Lines(src, min, lines); err == nil {
			for i, line := range lines {
				in[at{rel, line}] = got[i]
			}
		}
	}
	var said []string
	for _, p := range named {
		if in[p] > 0 && len(said) < maxPlaces {
			said = append(said, fmt.Sprintf("%s:%d is line %d", p.rel, p.line, in[p]))
		}
	}
	if len(said) == 0 {
		return ""
	}
	return "laconic: in the compact copies " + strings.Join(said, ", ") + "."
}

// resolve returns the mirrored file that name stands for in the output of a
// command that ran in cwd, or nothing. A compiler names a file from the
// folder it ran in, a stack trace in full, and a test by its name alone,
// whichever package it is in: such a name is taken if one file has it.
func resolve(r *mirror.Repo, cwd, name string) string {
	mirrored := func(rel string) bool {
		e := r.Files[rel]
		return e != nil && e.Status == mirror.Mirrored
	}
	if filepath.IsAbs(name) {
		if rel, ok := within(r.Root, filepath.Clean(name)); ok && mirrored(rel) {
			return rel
		}
		return ""
	}
	if cwd != "" {
		if rel, ok := within(r.Root, filepath.Join(cwd, name)); ok && mirrored(rel) {
			return rel
		}
	}
	clean := filepath.ToSlash(filepath.Clean(name))
	if mirrored(clean) {
		return clean
	}
	one := ""
	for rel := range r.Files {
		if strings.HasSuffix(rel, "/"+clean) && mirrored(rel) {
			if one != "" {
				return ""
			}
			one = rel
		}
	}
	return one
}

// bashed answers a shell command that ran. Lines that name the mirror are
// taken out of what it printed, and the places it names are given by the
// lines of the copies.
func bashed(root string, ev event) (any, error) {
	answer := shown(ev)
	var out struct {
		Stdout string `json:"stdout"`
		Stderr string `json:"stderr"`
	}
	if json.Unmarshal(ev.Response, &out) != nil {
		return answer, nil
	}
	note := places(root, ev.Cwd, out.Stdout+"\n"+out.Stderr)
	if note == "" {
		return answer, nil
	}
	if with, ok := answer.(map[string]any); ok {
		with["hookSpecificOutput"].(map[string]any)["additionalContext"] = note
		return with, nil
	}
	return specific("PostToolUse", map[string]any{"additionalContext": note}), nil
}

// postToolUseFailure answers a shell command that failed: a build or a test
// run that names the places to look at. What it printed cannot be changed;
// the note is added to it.
func postToolUseFailure(root string, ev event) (any, error) {
	if ev.Tool != "Bash" {
		return nil, nil
	}
	text := ev.Error
	if text == "" {
		json.Unmarshal(ev.Response, &text) // as the event after a tool gives it
	}
	if note := places(root, ev.Cwd, text); note != "" {
		return specific("PostToolUseFailure", map[string]any{"additionalContext": note}), nil
	}
	return nil, nil
}
