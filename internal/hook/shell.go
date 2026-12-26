package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/stgleb/laconic/internal/mirror"
)

// command is one program run by a shell command line.
type command struct {
	words []string // its name and arguments, quotes taken off
	outs  []string // the files its output is sent to
	piped bool     // it reads what the command before it writes
}

// commands takes a shell command line apart, as far as it takes to see
// which programs run on which files. It knows quotes, the ways commands are
// joined, command substitution, redirection and here-documents. It expands
// nothing: a word with a variable in it stays as it was written.
func commands(line string) []command {
	type frame struct {
		cur    command
		word   []byte
		inWord bool
		next   byte
	}
	var (
		out    []command
		cur    command
		word   []byte
		inWord bool
		next   byte     // what the next word is: '>' an output file, '<' an input file, 'h' the end mark of a here-document, 'x' nothing of interest
		marks  []string // here-documents that start at the next line break
		modes  = []byte{' '}
		frames []frame
	)
	endWord := func() {
		if !inWord {
			return
		}
		w := string(word)
		word, inWord = word[:0], false
		switch next {
		case '>':
			cur.outs = append(cur.outs, w)
		case 'h':
			marks = append(marks, w)
		case 'x':
		default:
			cur.words = append(cur.words, w)
		}
		next = 0
	}
	endCommand := func(piped bool) {
		endWord()
		if len(cur.words) > 0 || len(cur.outs) > 0 {
			out = append(out, cur)
		}
		cur = command{piped: piped}
	}
	push := func(mode byte) {
		frames = append(frames, frame{cur, slices.Clone(word), inWord, next})
		cur, word, inWord, next = command{}, nil, false, 0
		modes = append(modes, mode)
	}
	pop := func() {
		endCommand(false)
		f := frames[len(frames)-1]
		frames, modes = frames[:len(frames)-1], modes[:len(modes)-1]
		cur, word, inWord, next = f.cur, f.word, f.inWord, f.next
	}
	// fd drops a file descriptor number written right before a redirection.
	fd := func() {
		if inWord && strings.Trim(string(word), "0123456789") == "" {
			word, inWord = word[:0], false
		}
		endWord()
	}
	at := func(i int, s string) bool { return strings.HasPrefix(line[i:], s) }
	for i := 0; i < len(line); i++ {
		c := line[i]
		if modes[len(modes)-1] == '"' {
			switch {
			case c == '"':
				modes = modes[:len(modes)-1]
			case c == '\\' && i+1 < len(line):
				i++
				word = append(word, line[i])
			case at(i, "$("):
				i++
				push('(')
			case c == '`':
				push('`')
			default:
				word = append(word, c)
			}
			continue
		}
		switch {
		case c == ' ' || c == '\t':
			endWord()
		case c == '\n':
			endCommand(false)
			for _, mark := range marks { // the text of a here-document is not a command
				for {
					end := strings.IndexByte(line[i+1:], '\n')
					text := line[i+1:]
					if end >= 0 {
						text = text[:end]
					}
					i += len(text) + 1
					if end < 0 || strings.TrimLeft(text, "\t") == mark {
						break
					}
				}
			}
			marks = nil
			if i >= len(line) {
				i = len(line) - 1
			}
		case c == '#' && !inWord:
			for i+1 < len(line) && line[i+1] != '\n' {
				i++
			}
		case c == '\'':
			inWord = true
			for i++; i < len(line) && line[i] != '\''; i++ {
				word = append(word, line[i])
			}
		case c == '"':
			inWord = true
			modes = append(modes, '"')
		case c == '\\' && i+1 < len(line):
			if i++; line[i] != '\n' {
				inWord = true
				word = append(word, line[i])
			}
		case at(i, "$("):
			i++
			inWord = true
			word = append(word, "$()"...)
			push('(')
		case c == '`':
			if modes[len(modes)-1] == '`' {
				pop()
			} else {
				inWord = true
				word = append(word, "$()"...)
				push('`')
			}
		case c == '(':
			endWord()
			push('(')
		case c == ')':
			if modes[len(modes)-1] == '(' {
				pop()
			} else {
				endCommand(false)
			}
		case c == ';':
			endCommand(false)
		case c == '&':
			switch {
			case at(i, "&&"):
				i++
				endCommand(false)
			case at(i, "&>"):
				i++
				if at(i, ">>") {
					i++
				}
				endWord()
				next = '>'
			default:
				endCommand(false)
			}
		case c == '|':
			switch {
			case at(i, "||"):
				i++
				endCommand(false)
			case at(i, "|&"):
				i++
				endCommand(true)
			default:
				endCommand(true)
			}
		case c == '>':
			fd()
			next = '>'
			if at(i, ">>") || at(i, ">|") {
				i++
			} else if at(i, ">&") {
				i++
				next = 'x' // another descriptor, not a file
			}
		case c == '<':
			fd()
			switch {
			case at(i, "<<<"):
				i += 2
				next = 'x'
			case at(i, "<<"):
				i++
				if at(i+1, "-") {
					i++
				}
				next = 'h'
			case at(i, "<("):
				// the command in the brackets is taken apart in its turn
			default:
				next = '<'
			}
		default:
			inWord = true
			word = append(word, c)
		}
	}
	for len(frames) > 0 {
		pop()
	}
	endCommand(false)
	return out
}

// Programs that print the files they are given, or write to them.
var printers = map[string]bool{
	"cat": true, "tac": true, "nl": true, "head": true, "tail": true, "less": true, "more": true, "bat": true,
	"sed": true, "awk": true, "gawk": true, "cut": true, "sort": true, "uniq": true, "paste": true,
	"strings": true, "od": true, "xxd": true, "hexdump": true, "diff": true, "sdiff": true, "colordiff": true,
	"tee": true,
}

var searchers = map[string]bool{"grep": true, "egrep": true, "fgrep": true, "rg": true, "ag": true, "ack": true}

// Words that stand before the name of the program a command runs.
var before = map[string]bool{
	"{": true, "!": true, "if": true, "then": true, "else": true, "elif": true, "while": true, "until": true, "do": true,
	"time": true, "sudo": true, "command": true, "exec": true, "nohup": true, "nice": true, "env": true,
}

var assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// program returns the name of the program a command runs and its arguments.
func (c command) program() (string, []string) {
	words := c.words
	for len(words) > 0 && (before[words[0]] || assignment.MatchString(words[0])) {
		words = words[1:]
	}
	if len(words) == 0 {
		return "", nil
	}
	return filepath.Base(words[0]), words[1:]
}

// shell refuses a shell command that would print a source file as it is on
// disk, or write to one. It sees the plain cases, a program named with the
// file: a script that opens the file itself gets through.
func shell(root string, ev event) (any, error) {
	line, _ := ev.Input["command"].(string)
	all := commands(line)
	if !slices.ContainsFunc(all, func(c command) bool {
		name, _ := c.program()
		return len(c.outs) > 0 || printers[name] || searchers[name] || name == "git" || name == "gofmt" || name == "goimports"
	}) {
		return nil, nil
	}
	if _, err := os.Stat(filepath.Join(root, mirror.Dir)); err != nil {
		return nil, nil
	}
	r, err := mirror.OpenDefault(root)
	if err != nil {
		return nil, nil
	}
	g := guard{root: root, repo: r, cwd: ev.Cwd}
	if _, err := os.Stat(gitMarker(root, ev.Session)); err == nil {
		g.filtered = true
	}
	for _, c := range all {
		if why := g.check(c); why != "" {
			return deny(why), nil
		}
	}
	return nil, nil
}

// guard looks at the commands of one command line in turn.
type guard struct {
	root string
	repo *mirror.Repo
	cwd  string // where the next command runs; empty once that cannot be told
	// filtered says that in the session the command is from, git shows
	// source files through laconic, in compact form: see gitFilter.
	filtered bool
}

func (g *guard) reads(rel string) string {
	return "laconic: this would print " + rel + " as it is on disk. Source files are read in compact form only: " +
		"use Read, which takes a part of a file with offset and limit, and Grep."
}

func (g *guard) writes(rel string) string {
	return "laconic: this would write " + rel + " directly. Source files are changed through their compact copy only: " +
		"Read " + rel + ", then Edit or Write the copy that Read names."
}

const diffs = "laconic: this would print source files as they are on disk. `git diff --stat` and `git status` show what changed; " +
	"for the text of a file use Read and Grep, which give its compact form."

const patches = "laconic: in this session git shows source files in compact form, and a diff of that form does not apply as a patch. " +
	"To keep a change, commit or stash it, or use `git format-patch`; to look at it, let git print it."

// here reports whether the next command runs in the repository, as far as
// that can be told. In another one git's filter leaves files as they are.
func (g *guard) here() bool {
	if g.cwd == "" || g.cwd == g.root {
		return true
	}
	_, in := within(g.root, g.cwd)
	return in
}

// abs returns the absolute path that a word names, or nothing if that
// cannot be told from the word.
func (g *guard) abs(word string) string {
	switch {
	case word == "" || strings.ContainsAny(word, "$~"):
		return ""
	case filepath.IsAbs(word):
		return filepath.Clean(word)
	case g.cwd == "":
		return ""
	}
	return filepath.Join(g.cwd, word)
}

// files returns the paths a word stands for: itself, or what it matches as
// a pattern.
func (g *guard) files(word string) []string {
	path := g.abs(word)
	if path == "" {
		return nil
	}
	if strings.ContainsAny(word, "*?[") {
		if found, _ := filepath.Glob(path); len(found) > 0 {
			return found
		}
	}
	return []string{path}
}

// source returns the repository path of the source file at path, or of one
// below it that passes want if path is a folder and deep is set.
func (g *guard) source(path string, deep bool, want func(string) bool) string {
	rel, in := "", path == g.root
	if !in {
		if rel, in = within(g.root, path); !in || rel == mirror.Dir || strings.HasPrefix(rel, mirror.Dir+"/") {
			return ""
		}
	}
	if e := g.repo.Files[rel]; e != nil {
		if e.Status == mirror.Mirrored {
			return rel
		}
		return ""
	}
	if !deep {
		return ""
	}
	for _, f := range g.repo.Sorted() {
		below := f
		if rel != "" {
			var ok bool
			if below, ok = strings.CutPrefix(f, rel+"/"); !ok {
				continue
			}
		}
		if g.repo.Files[f].Status == mirror.Mirrored && (want == nil || want(below)) {
			return f
		}
	}
	return ""
}

func (g *guard) check(c command) string {
	for _, out := range c.outs {
		if path := g.abs(out); path != "" {
			if rel := g.source(path, false, nil); rel != "" {
				return g.writes(rel)
			}
		}
	}
	name, args := c.program()
	switch {
	case name == "cd" || name == "pushd":
		to := ""
		if len(args) == 1 {
			to = g.abs(args[0])
		}
		g.cwd = to
	case printers[name]:
		for _, arg := range args {
			if strings.HasPrefix(arg, "-") {
				continue
			}
			for _, path := range g.files(arg) {
				if rel := g.source(path, false, nil); rel != "" {
					if name == "tee" {
						return g.writes(rel)
					}
					return g.reads(rel)
				}
			}
		}
	case searchers[name]:
		return g.search(name, args, c.piped)
	case name == "git":
		return g.git(args, kept(c.outs))
	case name == "gofmt" || name == "goimports":
		// With -l it lists names and with -w it rewrites the layout;
		// otherwise it prints the file, or what it would change in it.
		if has(args, "-d") || !has(args, "-l") && !has(args, "-w") {
			for _, arg := range args {
				if strings.HasPrefix(arg, "-") {
					continue
				}
				for _, path := range g.files(arg) {
					if rel := g.source(path, true, nil); rel != "" {
						return g.reads(rel)
					}
				}
			}
		}
	}
	return ""
}

// has reports whether one of the options is among args, alone or with a
// value joined on.
func has(args []string, options ...string) bool {
	return slices.ContainsFunc(args, func(arg string) bool {
		return slices.ContainsFunc(options, func(o string) bool {
			return arg == o || strings.HasPrefix(arg, o+"=") || len(o) == 2 && o != "-s" && o != "-q" && o != "-p" && o != "-u" && strings.HasPrefix(arg, o)
		})
	})
}

// Options of the search programs that take a value in the next word.
var (
	grepValued = map[string]bool{"-e": true, "-f": true, "-m": true, "-A": true, "-B": true, "-C": true, "-d": true, "-D": true,
		"--regexp": true, "--file": true, "--max-count": true, "--after-context": true, "--before-context": true, "--context": true,
		"--include": true, "--exclude": true, "--exclude-dir": true, "--label": true}
	rgValued = map[string]bool{"-e": true, "-f": true, "-m": true, "-A": true, "-B": true, "-C": true, "-g": true, "-t": true, "-T": true,
		"-j": true, "-M": true, "-d": true, "-E": true, "-r": true,
		"--regexp": true, "--file": true, "--max-count": true, "--after-context": true, "--before-context": true, "--context": true,
		"--glob": true, "--iglob": true, "--type": true, "--type-not": true, "--threads": true, "--max-columns": true, "--max-depth": true,
		"--encoding": true, "--replace": true, "--sort": true, "--sortr": true, "--color": true, "--colors": true, "--max-filesize": true}
)

// search checks a grep, an rg and the like: it must not print lines of
// source files as they are on disk.
func (g *guard) search(name string, args []string, piped bool) string {
	valued, deep := grepValued, name == "git grep"
	if name == "rg" || name == "ag" || name == "ack" {
		valued, deep = rgValued, true
	}
	var paths, globs []string
	kind, quiet, pattern := "", false, false
	option := func(key, value string) {
		switch key {
		case "--include", "--glob", "--iglob", "-g":
			globs = append(globs, value)
		case "--type", "-t":
			kind = value
		case "--regexp", "--file", "-e", "-f":
			pattern = true
		}
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
		case strings.HasPrefix(arg, "--"):
			key, value, joined := strings.Cut(arg, "=")
			if !joined && valued[key] && i+1 < len(args) {
				i++
				value = args[i]
			}
			option(key, value)
			switch key {
			case "--recursive", "--dereference-recursive":
				deep = true
			case "--files-with-matches", "--files-without-match", "--count", "--count-matches", "--quiet", "--silent", "--files":
				quiet = true
			}
		case len(arg) > 1 && arg[0] == '-':
			for j := 1; j < len(arg); j++ {
				if key := "-" + arg[j:j+1]; valued[key] {
					value := arg[j+1:]
					if value == "" && i+1 < len(args) {
						i++
						value = args[i]
					}
					option(key, value)
					break
				}
				switch arg[j] {
				case 'r', 'R':
					deep = true
				case 'l', 'L', 'c', 'q':
					quiet = true
				}
			}
		case !pattern:
			pattern = true
		default:
			paths = append(paths, arg)
		}
	}
	if quiet {
		return "" // names and counts, no lines
	}
	if len(paths) == 0 {
		if !deep || piped {
			return "" // it searches what it is sent
		}
		paths = []string{"."}
	}
	want := filter(map[string]any{"glob": strings.Join(globs, " "), "type": kind})
	for _, arg := range paths {
		for _, path := range g.files(arg) {
			if rel := g.source(path, deep, want); rel != "" {
				return g.reads(rel)
			}
		}
	}
	return ""
}

// kept reports whether what a command prints is sent to a file that keeps
// it, as against shown, or sent nowhere.
func kept(outs []string) bool {
	return slices.ContainsFunc(outs, func(out string) bool {
		return !strings.HasPrefix(out, "&") && !strings.HasPrefix(out, "/dev/")
	})
}

// git checks a git command: a diff, a show or a blame prints source files.
// saved says that what it prints goes to a file.
func (g *guard) git(args []string, saved bool) string {
	cwd := g.cwd
	defer func() { g.cwd = cwd }()
	i := 0
	for ; i < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		switch args[i] {
		case "-C":
			if i++; i < len(args) {
				g.cwd = g.abs(args[i])
			}
		case "-c":
			i++
		}
	}
	if i >= len(args) {
		return ""
	}
	sub, rest := args[i], args[i+1:]
	patch := has(rest, "-p", "-u", "--patch")
	brief := !patch && has(rest, "--stat", "--shortstat", "--numstat", "--name-only", "--name-status", "--summary", "--dirstat",
		"--quiet", "-q", "-s", "--no-patch")
	// What these print of a source file is its compact form when laconic
	// is git's filter, unless the command leaves the filter out or compares
	// files that are not the repository's. A stash is shown without it.
	compact := g.filtered && !has(rest, "--no-textconv", "--binary", "--no-index")
	// A diff that is written to a file is a patch in the making, and one
	// of compact text applies to no file. git can write the file itself.
	saved = saved || slices.ContainsFunc(rest, func(arg string) bool {
		return arg == "--output" || strings.HasPrefix(arg, "--output=")
	})
	patched := func() string {
		if compact && saved && g.here() && g.pathspecs(rest, true, false) != "" {
			return patches
		}
		return g.pathspecs(rest, true, compact)
	}
	switch sub {
	case "diff", "show":
		if !brief {
			return patched()
		}
	case "log", "whatchanged", "reflog":
		if has(rest, "-L") { // lines by their numbers in the real file
			return g.pathspecs(rest, true, false)
		}
		if patch {
			return patched()
		}
	case "stash":
		if patch && slices.Contains(rest, "show") {
			return diffs
		}
	case "blame":
		return g.pathspecs(rest, false, compact)
	case "annotate", "cat-file":
		return g.pathspecs(rest, false, false)
	case "grep":
		return g.search("git grep", rest, false)
	}
	return ""
}

// blob returns the file that a word names as a commit holds it, HEAD:a.go,
// or as the index does, :a.go and :2:a.go. git prints such a file as it is.
func blob(arg string) (file string, ok bool) {
	rev, file, ok := strings.Cut(arg, ":")
	if !ok || strings.HasPrefix(arg, "-") {
		return "", false
	}
	if stage, rest, staged := strings.Cut(file, ":"); rev == "" && staged && len(stage) == 1 && '0' <= stage[0] && stage[0] <= '3' {
		file = rest
	}
	return file, file != ""
}

// pathspecs checks the files a git command is limited to. With none, the
// command covers every file; whole says whether that is to be refused.
// compact says that the command shows source files through laconic's
// filter: then only a file as a commit or the index holds it is refused,
// which git prints as it is.
func (g *guard) pathspecs(args []string, whole, compact bool) string {
	if compact {
		for _, arg := range args {
			if arg == "--" {
				break
			}
			if file, ok := blob(arg); ok && g.repo.Handles(filepath.ToSlash(filepath.Clean(file))) {
				return g.reads(file)
			}
		}
		return ""
	}
	var specs []string
	blobs := false
	if i := slices.Index(args, "--"); i >= 0 {
		specs = args[i+1:]
	} else {
		for _, arg := range args {
			if strings.HasPrefix(arg, "-") {
				continue
			}
			if file, ok := blob(arg); ok {
				// A file as a commit holds it, or the index.
				if g.repo.Handles(filepath.ToSlash(filepath.Clean(file))) {
					return g.reads(file)
				}
				blobs = true
				continue
			}
			if path := g.abs(arg); path != "" {
				if _, err := os.Stat(path); err == nil {
					specs = append(specs, arg)
				}
			}
		}
	}
	if len(specs) == 0 {
		if whole && !blobs {
			return diffs
		}
		return ""
	}
	for _, spec := range specs {
		for _, path := range g.files(spec) {
			if rel := g.source(path, true, nil); rel != "" {
				return g.reads(rel)
			}
		}
	}
	return ""
}

// shown takes the lines that name mirror files out of what a shell command
// printed, unless the command names the mirror itself. A program that walks
// the tree for source files, a formatter or a find, lists the copies too.
func shown(ev event) any {
	if line, _ := ev.Input["command"].(string); strings.Contains(line, mirror.Dir) {
		return nil
	}
	var out map[string]any
	if json.Unmarshal(ev.Response, &out) != nil {
		return nil
	}
	text, _ := out["stdout"].(string)
	if !strings.Contains(text, mirror.Dir+"/") {
		return nil
	}
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if !strings.HasPrefix(line, mirror.Dir+"/") && !strings.Contains(line, "/"+mirror.Dir+"/") {
			kept = append(kept, line)
		}
	}
	if len(kept) == len(lines) {
		return nil
	}
	out["stdout"] = strings.Join(kept, "\n")
	return specific("PostToolUse", map[string]any{"updatedToolOutput": out})
}
