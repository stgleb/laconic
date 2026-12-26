// Package hook answers Claude Code's hook events, so that an agent reads
// and changes the mirror copy of a source file, never the original.
//
// A session goes like this. At its start the mirror is set up or brought up
// to date, and the agent is told how the files are served. A Read or a Grep
// of source files is pointed at their copies. The agent edits a copy, and
// after each Edit or Write the change is merged into the original. A shell
// command that would print or write an original is refused.
//
// One thing shapes this. Claude Code checks an Edit before it asks any
// hook: the text to replace must be in the file the agent named. An Edit
// can therefore not be moved from the original to the copy unseen, as a
// Read can; the agent has to name the copy, and is told where it is.
package hook

import (
	"bytes"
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
	Session  string          `json:"session_id"`
	Agent    string          `json:"agent_id"` // of a subagent; empty for the agent the user talks to
	Source   string          `json:"source"`   // of a session start: startup, resume, clear, compact, fork
	Tool     string          `json:"tool_name"`
	Input    map[string]any  `json:"tool_input"`
	Response json.RawMessage `json:"tool_response"`
	Error    string          `json:"error"` // of a tool call that failed
}

// events are the hooks by name, as the command line gives it.
var events = map[string]func(root string, ev event) (any, error){
	"session-start":         sessionStart,
	"pre-tool-use":          preToolUse,
	"post-tool-use":         postToolUse,
	"post-tool-use-failure": postToolUseFailure,
}

// Run handles one event, named as on the command line: session-start,
// pre-tool-use, post-tool-use or post-tool-use-failure. in is the event as
// Claude Code describes it; what Run writes to out is the answer, and no
// answer means "carry on".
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
	handle := events[name]
	if handle == nil {
		return fmt.Errorf("unknown hook event %q", name)
	}
	answer, err := func() (answer any, err error) {
		// An error leaves the tool call alone. A panic would not: the
		// command would exit with 2, which blocks the call.
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("laconic %s hook: %v", name, p)
			}
		}()
		return handle(root, ev)
	}()
	if err != nil || answer == nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return enc.Encode(answer)
}

func mirrorDir(root string) string { return filepath.Join(root, mirror.Dir, "mirror") }

// sync brings the mirror of the repository at root up to date, setting it
// up on first use. adopt, if not empty, is a copy to make an original of
// first. With keep, a copy that an edit left out of minified form stays as
// it is: the agent that wrote it goes on from that text. sync returns nil
// for a repository with nothing to mirror.
func sync(root, adopt string, keep bool, written ...string) (r *mirror.Repo, adopted bool, err error) {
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
	r.KeepEdits = keep
	for _, rel := range written {
		r.Written = rel
	}
	if adopt != "" {
		if adopted, err = r.Adopt(adopt); err != nil {
			return nil, false, err
		}
	}
	_, err = r.Sync()
	return r, adopted, err
}

// goesOn reports whether a session that starts with this source carries a
// conversation on: one that was resumed or forked, or has just been
// compacted. Claude Code runs the hook for those too.
func goesOn(source string) bool {
	return source == "resume" || source == "fork" || source == "compact"
}

func sessionStart(root string, ev event) (any, error) {
	// A new conversation starts from compact copies: those the last one
	// left as it wrote them are made compact again. A conversation that
	// goes on still holds the text it wrote, and edits by it. Its copies
	// stay as they are.
	r, _, err := sync(root, "", goesOn(ev.Source))
	if r == nil || err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(r.Sorted(), func(rel string) bool { return r.Files[rel].Status == mirror.Mirrored }) {
		return nil, nil
	}
	if ev.Source != "resume" && ev.Source != "fork" {
		// A new conversation has been told nothing, and one that was
		// compacted may have lost what it was told.
		forget(root, ev.Session)
	}
	// Every session pays for this note, so it says each thing once. What
	// it says of outlines and of matches numbered first..last is what
	// keeps an agent from reading whole files and windows of 200 lines.
	shell := "cat, sed, grep and git diff on source files are refused: use Read, Grep and `git diff --stat`."
	if gitFilter(root, r, ev.Session) {
		shell = "cat, sed and grep on source files are refused: use Read and Grep. " +
			"`git diff`, `git show`, `git log -p` and `git blame` show the compact form, so a change to a comment does not show there."
	}
	// What a copy looks like: an agent writes the text of an Edit by it.
	served := "laconic: source files are served compact: " +
		"no comments or indentation, one statement to a line, with the compact file's line numbers. "
	if r.Options.KeepLines {
		served = "laconic: source files are served without their comments and blank lines, with that copy's line numbers. "
		shell = strings.Replace(shell, "show the compact form", "show the same form", 1)
	}
	return specific("SessionStart", map[string]any{"additionalContext": served +
		"A long file opens as an outline, and a search match that begins a declaration is numbered first..last: " +
		"Read just those lines, with offset and limit. " +
		"To change a file, Edit or Write its copy, " + mirrorDir(root) + "/<same relative path>" + mirror.CopyExt + ": " +
		"the real file changes at once and keeps its comments. " +
		"Create a new file at its normal path. " +
		"Compiler and test output names the real file's lines; a note gives the copy's. " +
		shell}), nil
}

// specific wraps the answer fields that belong to one kind of event.
func specific(kind string, fields map[string]any) map[string]any {
	fields["hookEventName"] = kind
	return map[string]any{"hookSpecificOutput": fields}
}

// redirect answers a tool call with other input, and a note if there is one.
func redirect(input map[string]any, note string) any {
	fields := map[string]any{"updatedInput": input}
	if note != "" {
		fields["additionalContext"] = note
	}
	// The permission is left to the user's own rules.
	return specific("PreToolUse", fields)
}

// deny refuses a tool call and tells the agent why.
func deny(why string) any {
	return specific("PreToolUse", map[string]any{"permissionDecision": "deny", "permissionDecisionReason": why})
}

func clone(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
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
// if it is a source file of the repository, or the path of its original if
// it is a copy. A copy is known by its place in the mirror, with or without
// the ending of its name.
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
		return "", strings.TrimSuffix(rel, mirror.CopyExt)
	}
	if rel, ok := within(root, path); ok && rel != mirror.Dir && !strings.HasPrefix(rel, mirror.Dir+"/") {
		return rel, ""
	}
	return "", ""
}

func preToolUse(root string, ev event) (any, error) {
	switch ev.Tool {
	case "Read", "Edit", "Write":
		return file(root, ev)
	case "Grep":
		return grep(root, ev)
	case "Bash":
		return shell(root, ev)
	}
	return nil, nil
}

// file points a Read, an Edit or a Write that names a source file at the
// file's compact copy.
func file(root string, ev event) (any, error) {
	rel, named := target(root, ev)
	if rel == "" {
		if named == "" {
			return nil, nil
		}
		return copyNamed(root, ev, named)
	}
	if r, err := mirror.OpenDefault(root); err != nil || !r.Handles(rel) {
		return nil, err
	}
	r, _, err := sync(root, "", true)
	if r == nil || err != nil {
		return nil, err
	}
	if e := r.Files[rel]; e == nil || e.Status != mirror.Mirrored {
		return nil, nil // a new file, or one that is served as it is
	}
	copy := r.MirrorPath(rel)
	input := clone(ev.Input)
	input["file_path"] = copy
	switch ev.Tool {
	case "Read":
		if path, note := outline(root, r, ev, rel); path != "" {
			input["file_path"] = path
			return redirect(input, note), nil
		}
		note := ""
		if !told(root, ev, rel) {
			note = "laconic: to change it, Edit " + copy + ", with no other Read first."
		}
		return redirect(input, note), nil
	case "Edit":
		// Claude Code found the text in the real file. It is of use
		// only if the copy holds it too, where the Edit will run.
		old, _ := ev.Input["old_string"].(string)
		min, _ := os.ReadFile(copy)
		if n := strings.Count(string(min), old); old == "" || n == 0 || n > 1 && ev.Input["replace_all"] != true {
			return deny("laconic: " + rel + " is changed through its compact copy. Edit " + copy + ", with text as Read shows it."), nil
		}
	}
	return redirect(input, ""), nil
}

// copyNamed answers a call that names a file in the mirror: the copy of
// rel.
//
// An Edit is made on a copy that is up to date. The original may have
// changed since the agent read the copy, by a formatter, a generator or the
// user's editor. The merge after the Edit would then find both sides
// changed, drop the edit and have the agent read the file again. Synced
// first, the copy holds that change and the edit lands next to it. A Write
// is not synced for: it puts a whole file in place of the copy, from what
// the agent knew, and would take the other change out again unseen.
//
// An agent that makes the path up from the file's own leaves out the ending
// a copy has. A Read or a Write so named is sent to the copy. An Edit so
// named never gets here: Claude Code looks for the file before it asks.
func copyNamed(root string, ev event, rel string) (any, error) {
	r, err := mirror.OpenDefault(root)
	if err != nil || !r.Handles(rel) {
		return nil, err
	}
	path, _ := ev.Input["file_path"].(string)
	copy := r.MirrorPath(rel)
	switch {
	case ev.Tool == "Edit":
		_, _, err := sync(root, "", true)
		return nil, err
	case ev.Tool == "Read":
		if _, err := os.Stat(copy); err != nil {
			return nil, nil // no copy to read: the call fails as it would have
		}
		if path, note := outline(root, r, ev, rel); path != "" {
			input := clone(ev.Input)
			input["file_path"] = path
			return redirect(input, note), nil
		}
		if strings.HasSuffix(path, mirror.CopyExt) {
			return nil, nil
		}
	case strings.HasSuffix(path, mirror.CopyExt):
		return nil, nil
	}
	input := clone(ev.Input)
	input["file_path"] = copy
	return redirect(input, ""), nil
}

func postToolUse(root string, ev event) (any, error) {
	switch ev.Tool {
	case "Glob":
		return glob(ev), nil
	case "Grep":
		return found(root, ev), nil
	case "Bash":
		return bashed(root, ev)
	case "Edit", "Write":
		return edited(root, ev)
	}
	return nil, nil
}

// edited carries an Edit or a Write into the original, and tells the agent
// in a few words that it is there, or that it could not be carried. An
// agent that was told nothing ran git diff to see for itself.
func edited(root string, ev event) (any, error) {
	rel, copy := target(root, ev)
	if rel == "" && copy == "" {
		return nil, nil
	}
	orig := filepath.Join(root, filepath.FromSlash(rel+copy))
	before, _ := os.ReadFile(orig)
	var written []string
	if ev.Tool == "Write" && rel != "" {
		written = append(written, rel)
	}
	r, adopted, err := sync(root, copy, true, written...)
	if r == nil || err != nil {
		return nil, err
	}
	name := rel + copy // one of the two
	if why, rejected := r.Rejected[name]; rejected {
		return map[string]any{"decision": "block", "reason": "laconic: this change was NOT applied to " + name + ": " + why +
			". The compact copy shows " + name + " as it is now, without your change. " +
			"Read " + name + " and make the change again."}, nil
	}
	if adopted {
		return specific("PostToolUse", map[string]any{"additionalContext": "laconic: created " + name + "."}), nil
	}
	if after, err := os.ReadFile(orig); err == nil && !bytes.Equal(before, after) {
		return specific("PostToolUse", map[string]any{"additionalContext": "laconic: " + name + " is updated."}), nil
	}
	return nil, nil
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
