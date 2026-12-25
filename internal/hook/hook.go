// Package hook answers Claude Code's hook events, so that an agent reads
// the mirror copy of a file in place of the original and its edits of the
// copy reach the original.
//
// A session goes like this. At its start the mirror is set up or brought up
// to date, and the agent is told how the files are served. A Read of a
// mirrored file is pointed at its copy. The agent edits the copy, and after
// each Edit or Write the change is merged into the original.
package hook

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stgleb/laconic/internal/mirror"
)

// event is what Claude Code hands a hook on standard input.
type event struct {
	Cwd      string          `json:"cwd"`
	Tool     string          `json:"tool_name"`
	Input    map[string]any  `json:"tool_input"`
	Response json.RawMessage `json:"tool_response"`
}

// Run handles one event, named as on the command line: session-start,
// pre-tool-use or post-tool-use. in is the event as Claude Code describes
// it; what Run writes to out is the answer, and no answer means "carry on".
//
// Outside a git repository, in one with nothing to mirror, and with
// LACONIC_OFF set, Run does nothing.
func Run(name string, in io.Reader, out io.Writer) error {
	if os.Getenv("LACONIC_OFF") != "" {
		return nil
	}
	var ev event
	if err := json.NewDecoder(in).Decode(&ev); err != nil {
		return fmt.Errorf("hook input: %w", err)
	}
	dir := os.Getenv("CLAUDE_PROJECT_DIR")
	if dir == "" {
		dir = ev.Cwd
	}
	top, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return nil
	}
	root := strings.TrimSpace(string(top))
	var answer any
	switch name {
	case "session-start":
		answer, err = sessionStart(root)
	case "pre-tool-use":
		answer, err = preToolUse(root, ev)
	case "post-tool-use":
		answer, err = postToolUse(root, ev)
	default:
		return fmt.Errorf("unknown hook event %q", name)
	}
	if err != nil || answer == nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return enc.Encode(answer)
}

// maxWhole is the size in bytes up to which a mirror copy is served. Claude
// Code's Read returns a file whole only up to a number of tokens (25,000 by
// default); a larger copy would come in pages of its own lines, and the
// agent would ask for the next page by numbers that are not the file's.
const maxWhole = 40 << 10

func mirrorDir(root string) string { return filepath.Join(root, mirror.Dir, "mirror") }

// sync brings the mirror of the repository at root up to date, setting it
// up on first use. adopt, if not empty, is a copy to make an original of
// first. sync returns nil for a repository with nothing to mirror.
func sync(root, adopt string) (r *mirror.Repo, adopted bool, err error) {
	if _, err := os.Stat(filepath.Join(root, mirror.Dir)); err != nil {
		r, err := mirror.OpenDefault(root)
		if err != nil {
			return nil, false, err
		}
		if has, err := r.HasSources(); err != nil || !has {
			return nil, false, err
		}
	}
	unlock, err := mirror.Lock(root)
	if err != nil {
		return nil, false, err
	}
	defer unlock()
	if r, err = mirror.OpenDefault(root); err != nil {
		return nil, false, err
	}
	if adopt != "" {
		if adopted, err = r.Adopt(adopt); err != nil {
			return nil, false, err
		}
	}
	_, err = r.Sync()
	return r, adopted, err
}

func sessionStart(root string) (any, error) {
	r, _, err := sync(root, "")
	if r == nil || err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(r.Sorted(), func(rel string) bool { return r.Files[rel].Status == mirror.Mirrored }) {
		return nil, nil
	}
	return specific("SessionStart", map[string]any{"additionalContext": "laconic: Read gives a source file of this repository in compact form: " +
		"comments left out, one declaration to a line. " +
		"To change a file, Edit its compact copy at " + mirrorDir(root) + "/<same relative path>, with text as Read showed it: " +
		"the edit is applied to the real file at once, and the real file keeps its comments and layout. " +
		"A comment you write in the copy on a line of its own is carried over too. " +
		"Line numbers in Grep, compiler and test output are those of the real file. " +
		"Create a new file at its normal path. " +
		"Read source files with Read, not with cat or sed: the compact form costs fewer tokens."}), nil
}

// specific wraps the answer fields that belong to one kind of event.
func specific(kind string, fields map[string]any) map[string]any {
	fields["hookEventName"] = kind
	return map[string]any{"hookSpecificOutput": fields}
}

// positive reports whether a tool input holds a number above zero.
func positive(v any) bool {
	n, _ := v.(float64)
	return n > 0
}

// within returns path relative to dir, slash-separated, if it lies inside.
func within(dir, path string) (string, bool) {
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// target returns the file a tool call names: its repository-relative path
// if it is a source file of the repository, or its path under the mirror if
// it is a copy.
func target(root string, ev event) (source, copy string) {
	path, _ := ev.Input["file_path"].(string)
	if path == "" {
		return "", ""
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(ev.Cwd, path)
	}
	path = filepath.Clean(path)
	if rel, ok := within(mirrorDir(root), path); ok {
		return "", rel
	}
	if rel, ok := within(root, path); ok && rel != mirror.Dir && !strings.HasPrefix(rel, mirror.Dir+"/") {
		return rel, ""
	}
	return "", ""
}

func preToolUse(root string, ev event) (any, error) {
	rel, _ := target(root, ev)
	if rel == "" || ev.Tool != "Read" && ev.Tool != "Write" {
		return nil, nil
	}
	if ev.Tool == "Read" && (positive(ev.Input["offset"]) || positive(ev.Input["limit"])) {
		// Lines of the real file, by the real file's numbers: they come
		// from Grep or the compiler and mean nothing in the copy. A range
		// that takes in the whole file is served the same way: an agent
		// that asks for one wants the file as it is.
		return nil, nil
	}
	if r, err := mirror.OpenDefault(root); err != nil || !r.Handles(rel) {
		return nil, err
	}
	r, _, err := sync(root, "")
	if r == nil || err != nil {
		return nil, err
	}
	if e := r.Files[rel]; e == nil || e.Status != mirror.Mirrored || e.MinBytes > maxWhole {
		return nil, nil
	}
	copy := r.MirrorPath(rel)
	if ev.Tool == "Write" {
		return specific("PreToolUse", map[string]any{
			"permissionDecision": "deny",
			"permissionDecisionReason": "laconic: " + rel + " is shown to you in compact form, and writing it whole would drop its comments. " +
				"Edit or Write its compact copy " + copy + " instead; the change is applied to " + rel + " for you.",
		}), nil
	}
	// The permission to read is left to the user's own rules.
	input := map[string]any{}
	for k, v := range ev.Input {
		input[k] = v
	}
	input["file_path"] = copy
	return specific("PreToolUse", map[string]any{
		"updatedInput": input,
		"additionalContext": "laconic: this is the compact copy of " + rel + ", stored at " + copy + ", and it counts as read. " +
			"To change " + rel + ", Edit that copy: the edit is applied to " + rel + " at once, comments and layout kept.",
	}), nil
}

func postToolUse(root string, ev event) (any, error) {
	if ev.Tool == "Glob" {
		return glob(ev), nil
	}
	if ev.Tool != "Edit" && ev.Tool != "Write" {
		return nil, nil
	}
	rel, copy := target(root, ev)
	if copy == "" {
		// An original changed: its copy is made again.
		if rel != "" {
			_, _, err := sync(root, "")
			return nil, err
		}
		return nil, nil
	}
	r, adopted, err := sync(root, copy)
	if r == nil || err != nil {
		return nil, err
	}
	note := ""
	switch why, rejected := r.Rejected[copy]; {
	case rejected:
		return map[string]any{"decision": "block", "reason": "laconic: this change was NOT applied to " + copy + ": " + why +
			". The compact copy shows " + copy + " as it is now, without your change. " +
			"Make the change again; if the Edit does not match, Read " + copy + " first."}, nil
	case adopted:
		note = "Created " + copy + "."
	case slices.Contains(r.Restored, copy):
		note = "Applied to " + copy + "."
	default:
		return nil, nil
	}
	return specific("PostToolUse", map[string]any{"additionalContext": "laconic: " + note}), nil
}

// glob takes the mirror's files out of what a Glob found, unless the mirror
// is what was asked for.
func glob(ev event) any {
	for _, key := range []string{"pattern", "path"} {
		if s, _ := ev.Input[key].(string); strings.Contains(s, mirror.Dir) {
			return nil
		}
	}
	var found map[string]any
	if json.Unmarshal(ev.Response, &found) != nil {
		return nil
	}
	names, _ := found["filenames"].([]any)
	kept := make([]any, 0, len(names))
	for _, n := range names {
		if s, _ := n.(string); !strings.HasPrefix(s, mirror.Dir+"/") && !strings.Contains(s, "/"+mirror.Dir+"/") {
			kept = append(kept, n)
		}
	}
	gone := len(names) - len(kept)
	if gone == 0 {
		return nil
	}
	found["filenames"] = kept
	for _, key := range []string{"numFiles", "totalMatches"} {
		if n, ok := found[key].(float64); ok {
			found[key] = n - float64(gone)
		}
	}
	return specific("PostToolUse", map[string]any{"updatedToolOutput": found})
}
