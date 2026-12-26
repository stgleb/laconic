package hook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/stgleb/laconic/internal/mirror"
	"github.com/stgleb/laconic/plugin"
)

// searched returns what a Grep is to search, a folder or a file: its
// absolute path, and its path in the repository, empty for the root. It
// reports false for a place outside the repository or in the mirror.
func searched(root string, ev event) (path, rel string, ok bool) {
	path, _ = ev.Input["path"].(string)
	if path == "" {
		path = ev.Cwd
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(ev.Cwd, path)
	}
	if path = filepath.Clean(path); path == root {
		return path, "", true
	}
	rel, ok = within(root, path)
	if !ok || rel == mirror.Dir || strings.HasPrefix(rel, mirror.Dir+"/") {
		return "", "", false
	}
	return path, rel, true
}

// forCopies sets the pattern of a search that is about to run on copies to
// the one that finds there what the agent's pattern finds in the files. The
// plugins that made the copies are asked, each named once.
func forCopies(input map[string]any, plugins ...string) {
	pattern, ok := input["pattern"].(string)
	if !ok {
		return
	}
	slices.Sort(plugins)
	for _, name := range slices.Compact(plugins) {
		p, _ := plugin.Get(name)
		if s, ok := p.(plugin.Searcher); ok {
			pattern = s.SearchPattern(pattern)
		}
	}
	input["pattern"] = pattern
}

// grep points a search that reaches source files at their compact copies,
// with a pattern that allows for how a copy is spelled. The mirror holds no
// other files, so such a search finds nothing in them; the agent is told
// which of them hold a match.
func grep(root string, ev event) (any, error) {
	path, rel, ok := searched(root, ev)
	if !ok {
		return nil, nil
	}
	r, _, err := sync(root, "", true)
	if r == nil || err != nil {
		return nil, err
	}
	input := clone(ev.Input)
	if e := r.Files[rel]; e != nil {
		if e.Status != mirror.Mirrored {
			return nil, nil
		}
		input["path"] = r.MirrorPath(rel)
		forCopies(input, e.Plugin)
		return redirect(input, ""), nil
	}
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		return nil, nil
	}
	files, err := r.List()
	if err != nil {
		return nil, err
	}
	want := filter(ev.Input)
	var sources, others []string
	for _, f := range files {
		below := f
		if rel != "" {
			if below, ok = strings.CutPrefix(f, rel+"/"); !ok {
				continue
			}
		}
		if !want(below) {
			continue
		}
		if e := r.Files[f]; e != nil && e.Status == mirror.Mirrored {
			sources = append(sources, e.Plugin)
		} else {
			others = append(others, f)
		}
	}
	if len(sources) == 0 {
		return nil, nil
	}
	forCopies(input, sources...)
	input["path"] = filepath.Join(mirrorDir(root), filepath.FromSlash(rel))
	// A filter by type cannot be told that a copy has an ending of its
	// own; the mirror holds source files only, so without the type the
	// search covers what the type did.
	delete(input, "type")
	if glob, _ := input["glob"].(string); glob != "" {
		input["glob"] = strings.Join(inMirror(patterns(glob)), " ")
	}
	return redirect(input, elsewhere(root, ev, others)), nil
}

// inMirror turns the patterns of a filter by name into ones that find the
// copies of the files they were written for.
//
// A copy has an ending of its own, so every pattern is given a second time
// with it; as it stands, a pattern still takes in the folders it names.
//
// A pattern with a folder in it, such as cmd/*.go, is told by the search
// tool from the folder the tool was started in, not from the one it
// searches. That folder is not the mirror, and such a pattern found
// nothing there. It is made to hold at any depth: it may then take in a
// folder of the same name further down, and it misses nothing.
func inMirror(patterns []string) []string {
	var out []string
	for _, pattern := range patterns {
		not := ""
		if strings.HasPrefix(pattern, "!") {
			not, pattern = "!", pattern[1:]
		}
		if strings.Contains(strings.TrimSuffix(pattern, "/"), "/") && !strings.HasPrefix(pattern, "**/") {
			pattern = "**/" + strings.TrimPrefix(pattern, "/")
		}
		out = append(out, not+pattern, not+pattern+mirror.CopyExt)
	}
	return out
}

// types are the file name endings of the file types a search is most often
// limited to. A type not listed here is taken for its own ending.
var types = map[string][]string{
	"go":       {".go"},
	"py":       {".py", ".pyi"},
	"python":   {".py", ".pyi"},
	"js":       {".js", ".jsx", ".mjs", ".cjs"},
	"ts":       {".ts", ".tsx", ".mts", ".cts"},
	"rust":     {".rs"},
	"ruby":     {".rb"},
	"java":     {".java"},
	"c":        {".c", ".h"},
	"cpp":      {".cpp", ".cc", ".cxx", ".hpp", ".hh", ".h"},
	"md":       {".md", ".markdown", ".mdx"},
	"markdown": {".md", ".markdown", ".mdx"},
	"yaml":     {".yaml", ".yml"},
	"sh":       {".sh", ".bash"},
}

// filter returns the test that a search's glob and type put on a file,
// which is given by its slash-separated path below the folder searched.
func filter(input map[string]any) func(string) bool {
	var ends []string
	if t, _ := input["type"].(string); t != "" {
		if ends = types[t]; ends == nil {
			ends = []string{"." + t}
		}
	}
	var yes, no []*regexp.Regexp
	glob, _ := input["glob"].(string)
	for _, pattern := range patterns(glob) {
		not := strings.HasPrefix(pattern, "!")
		for _, one := range braces(strings.TrimPrefix(pattern, "!")) {
			re := globRE(one)
			if re == nil {
				continue // not understood: it limits nothing
			}
			if not {
				no = append(no, re)
			} else {
				yes = append(yes, re)
			}
		}
	}
	match := func(res []*regexp.Regexp, rel string) bool {
		return slices.ContainsFunc(res, func(re *regexp.Regexp) bool { return re.MatchString(rel) })
	}
	return func(rel string) bool {
		if ends != nil && !slices.ContainsFunc(ends, func(end string) bool { return strings.HasSuffix(rel, end) }) {
			return false
		}
		return (len(yes) == 0 || match(yes, rel)) && !match(no, rel)
	}
}

// patterns splits a glob argument at spaces, and at commas outside braces.
func patterns(glob string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i <= len(glob); i++ {
		switch {
		case i < len(glob) && glob[i] == '{':
			depth++
		case i < len(glob) && glob[i] == '}':
			depth--
		case i == len(glob) || glob[i] == ' ' || glob[i] == ',' && depth <= 0:
			if i > start {
				out = append(out, glob[start:i])
			}
			start = i + 1
		}
	}
	return out
}

// braces expands the first {a,b} of a pattern, and so on for the rest.
func braces(pattern string) []string {
	open := strings.IndexByte(pattern, '{')
	if open < 0 {
		return []string{pattern}
	}
	depth, parts, start := 0, []string(nil), open+1
	for i := open; i < len(pattern); i++ {
		switch pattern[i] {
		case '{':
			depth++
		case ',':
			if depth == 1 {
				parts = append(parts, pattern[start:i])
				start = i + 1
			}
		case '}':
			if depth--; depth == 0 {
				parts = append(parts, pattern[start:i])
				var out []string
				for _, part := range parts {
					out = append(out, braces(pattern[:open]+part+pattern[i+1:])...)
				}
				return out
			}
		}
	}
	return []string{pattern} // no closing brace: as written
}

// globRE turns a glob of the kind .gitignore takes into an expression over
// a slash-separated path. A pattern without a slash matches a name at any
// depth, and a folder's name takes in all that is below the folder.
func globRE(glob string) *regexp.Regexp {
	anchored := strings.Contains(strings.TrimSuffix(glob, "/"), "/")
	glob = strings.Trim(glob, "/")
	var b strings.Builder
	b.WriteString("^")
	if !anchored {
		b.WriteString("(?:.*/)?")
	}
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; {
		case strings.HasPrefix(glob[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(glob[i:], "**"):
			b.WriteString(".*")
			i++
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		case c == '[':
			end := strings.IndexByte(glob[i+1:], ']')
			if end < 1 {
				b.WriteString(`\[`)
				break
			}
			class := glob[i+1 : i+1+end]
			if class[0] == '!' {
				class = "^" + class[1:]
			}
			b.WriteString("[" + class + "]")
			i += end + 1
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("(?:/.*)?$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil
	}
	return re
}

// elsewhere names the files, of those given, that hold a match for the
// search. They are not in the mirror, so the search itself leaves them out.
func elsewhere(root string, ev event, others []string) string {
	if len(others) == 0 {
		return ""
	}
	const unknown = "laconic: this searched the source files only. For other files, search again with a glob or a path that names them."
	pattern, _ := ev.Input["pattern"].(string)
	flags := "m"
	if ev.Input["-i"] == true {
		flags += "i"
	}
	if ev.Input["multiline"] == true {
		flags += "s"
	}
	re, err := regexp.Compile("(?" + flags + ")" + pattern)
	if err != nil {
		return unknown // written for another engine than this one
	}
	var hits []string
	left := 64 << 20 // bytes to read at most: the answer must not be waited for
	for _, f := range others {
		path := filepath.Join(root, filepath.FromSlash(f))
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
			continue
		}
		if left -= int(st.Size()); left < 0 {
			return unknown
		}
		data, err := os.ReadFile(path)
		if err != nil || bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
			continue // unreadable, or not text
		}
		if re.Match(data) {
			if shown, err := filepath.Rel(ev.Cwd, path); err == nil && !strings.HasPrefix(shown, "..") {
				f = filepath.ToSlash(shown)
			}
			hits = append(hits, f)
		}
	}
	if len(hits) == 0 {
		return ""
	}
	more := ""
	if len(hits) > 20 {
		more = fmt.Sprintf(" and %d more", len(hits)-20)
		hits = hits[:20]
	}
	return "laconic: this searched the source files. Files of other kinds match too: " + strings.Join(hits, ", ") + more +
		". Search those by path to see the lines."
}

// bare takes the ending of a copy's name out of the path that a line of a
// search's output starts with. The path ends where the line does, or at the
// number after it: ":12" on a line that matches, "-12" on one shown around a
// match.
func bare(line string) string {
	for at := 0; ; at += len(mirror.CopyExt) {
		i := strings.Index(line[at:], mirror.CopyExt)
		if i < 0 {
			return line
		}
		at += i
		rest := line[at+len(mirror.CopyExt):]
		if rest == "" || len(rest) > 1 && (rest[0] == ':' || rest[0] == '-') && '0' <= rest[1] && rest[1] <= '9' {
			return line[:at] + rest
		}
	}
}

// found shows what a search of the mirror found under the files' own names.
func found(root string, ev event) any {
	path, _ := ev.Input["path"].(string)
	if _, in := within(mirrorDir(root), path); !in && path != mirrorDir(root) {
		return nil
	}
	var out map[string]any
	if json.Unmarshal(ev.Response, &out) != nil {
		return nil
	}
	// Paths come absolute, or relative to the working folder.
	from := []string{mirrorDir(root) + "/"}
	to := []string{root + "/"}
	if rel, err := filepath.Rel(ev.Cwd, mirrorDir(root)); err == nil && ev.Cwd != "" {
		back, _ := filepath.Rel(ev.Cwd, root)
		if back == "." {
			back = ""
		} else {
			back += "/"
		}
		from, to = append(from, filepath.ToSlash(rel)+"/"), append(to, filepath.ToSlash(back))
	}
	changed := false
	rename := func(s string) string {
		for i := range from {
			if rest, ok := strings.CutPrefix(s, from[i]); ok {
				changed = true
				return to[i] + bare(rest)
			}
		}
		return s
	}
	if content, ok := out["content"].(string); ok {
		lines := strings.Split(content, "\n")
		for i, line := range lines {
			lines[i] = rename(line)
		}
		out["content"] = strings.Join(lines, "\n")
	}
	if names, ok := out["filenames"].([]any); ok {
		for i, name := range names {
			if s, ok := name.(string); ok {
				names[i] = rename(s)
			}
		}
	}
	if !changed {
		return nil
	}
	return specific("PostToolUse", map[string]any{"updatedToolOutput": out})
}
