// Package e2e runs the built laconic binary against a copy of this
// repository's own source code.
package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

var bin string

// copyExt ends the name of a mirror copy.
const copyExt = ".lc"

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "laconic-e2e-")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "laconic")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/laconic").CombinedOutput(); err != nil {
		os.Stderr.Write(out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// copyRepo copies this repository's go.mod and Go files into a new folder
// and returns it with the relative paths of the Go files.
func copyRepo(t *testing.T) (root string, goFiles []string) {
	t.Helper()
	root = t.TempDir()
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n != ".." && strings.HasPrefix(n, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel("..", path)
		if rel != "go.mod" && !strings.HasSuffix(rel, ".go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		dst := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if rel != "go.mod" {
			goFiles = append(goFiles, filepath.ToSlash(rel))
		}
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(goFiles) < 5 {
		t.Fatalf("found only %d Go files", len(goFiles))
	}
	return root, goFiles
}

// comments returns the comments in src that are not //go: directives.
func comments(src []byte) []string {
	fset := token.NewFileSet()
	var s scanner.Scanner
	s.Init(fset.AddFile("", fset.Base(), len(src)), src, nil, scanner.ScanComments)
	var found []string
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			return found
		}
		if tok == token.COMMENT && !strings.HasPrefix(lit, "//go:") {
			found = append(found, lit)
		}
	}
}

// laconic runs the binary in root and returns its output and exit code.
func laconic(t *testing.T, root string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"-C", root}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil && cmd.ProcessState == nil {
		t.Fatalf("laconic %v: %v", args, err)
	}
	return string(out), cmd.ProcessState.ExitCode()
}

func mustRun(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, code := laconic(t, root, args...)
	if code != 0 {
		t.Fatalf("laconic %v: exit %d\n%s", args, code, out)
	}
	return out
}

func read(t *testing.T, parts ...string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestInitMirrorsOwnSource(t *testing.T) {
	root, files := copyRepo(t)
	if out, code := laconic(t, root, "status"); code == 0 {
		t.Fatalf("status before init succeeded:\n%s", out)
	}
	out := mustRun(t, root, "init")
	if !strings.Contains(out, "served unchanged: 0 file(s)") {
		t.Errorf("some of our own files were not mirrored:\n%s\n%s", out, mustRun(t, root, "status"))
	}
	for _, rel := range files {
		src := read(t, root, rel)
		min := read(t, root, ".laconic", "mirror", rel+copyExt)
		if len(min) >= len(src) {
			t.Errorf("%s: mirror is not smaller (%d >= %d)", rel, len(min), len(src))
		}
		if c := comments(min); len(c) > 0 {
			t.Errorf("%s: mirror still has comments: %q", rel, c)
		}
		if _, err := os.Stat(filepath.Join(root, ".laconic", "map", rel+".map")); err != nil {
			t.Errorf("%s: no restore table", rel)
		}
	}
	mustRun(t, root, "verify")
	if string(read(t, root, ".laconic", ".gitignore")) != "*\n" {
		t.Error(".laconic does not ignore itself")
	}
	if !strings.Contains(string(read(t, root, "laconic.json")), `"go"`) {
		t.Error("laconic.json does not enable the go plugin")
	}
}

// The mirror must be the same program: build and test it in place of the
// originals.
func TestMirrorBuildsAndPassesTests(t *testing.T) {
	root, files := copyRepo(t)
	mustRun(t, root, "init")
	mod := t.TempDir()
	os.WriteFile(filepath.Join(mod, "go.mod"), read(t, root, "go.mod"), 0o644)
	for _, rel := range files {
		dst := filepath.Join(mod, rel)
		os.MkdirAll(filepath.Dir(dst), 0o755)
		if err := os.WriteFile(dst, read(t, root, ".laconic", "mirror", rel+copyExt), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"build", "./..."},
		{"vet", "./..."},
		{"test", "-short", "./plugin/...", "./plugins/...", "./internal/..."},
	} {
		cmd := exec.Command("go", args...)
		cmd.Dir = mod
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %v on the mirror: %v\n%s", args, err, out)
		}
	}
}

func TestEditSyncCycle(t *testing.T) {
	root, _ := copyRepo(t)
	mustRun(t, root, "init")
	const rel = "plugin/plugin.go"
	orig := filepath.Join(root, rel)
	mirror := filepath.Join(root, ".laconic", "mirror", rel+copyExt)

	// A valid edit: verify notices, sync repairs.
	edited := append(read(t, orig), "\nfunc added() int {\n\treturn 42\n}\n"...)
	os.WriteFile(orig, edited, 0o644)
	if out, code := laconic(t, root, "verify"); code != 1 || !strings.Contains(out, rel) {
		t.Fatalf("verify after edit: exit %d\n%s", code, out)
	}
	if out := mustRun(t, root, "sync"); !strings.HasPrefix(out, "1 file(s) updated") {
		t.Fatalf("sync: %s", out)
	}
	if !bytes.Contains(read(t, mirror), []byte("func added()int{\nreturn 42}")) {
		t.Error("mirror does not hold the edit")
	}
	mustRun(t, root, "verify")
	if out := mustRun(t, root, "sync"); !strings.HasPrefix(out, "0 file(s) updated") {
		t.Fatalf("second sync: %s", out)
	}

	// An original that does not scan is served unchanged, with no mirror.
	os.WriteFile(orig, append(edited, "var s = \"open\n"...), 0o644)
	mustRun(t, root, "sync")
	if _, err := os.Stat(mirror); err == nil {
		t.Error("unscannable file still has a mirror copy")
	}
	if out := mustRun(t, root, "status"); !strings.Contains(out, "unchanged: "+rel) {
		t.Errorf("status does not list the broken file:\n%s", out)
	}

	// Fixed again. Then an edit made in the mirror copy reaches the
	// original, and everything the edit did not touch is byte-identical.
	os.WriteFile(orig, edited, 0o644)
	mustRun(t, root, "sync")
	min := read(t, mirror)
	if !bytes.Contains(min, []byte("return 42")) {
		t.Fatal("mirror lost the function")
	}
	os.WriteFile(mirror, bytes.Replace(min, []byte("return 42"), []byte("return 43"), 1), 0o644)
	if out := mustRun(t, root, "sync"); !strings.Contains(out, "merged from mirror: "+rel) {
		t.Fatalf("sync after mirror edit:\n%s", out)
	}
	if want := bytes.Replace(edited, []byte("return 42"), []byte("return 43"), 1); !bytes.Equal(read(t, orig), want) {
		t.Errorf("original after mirror edit:\n%s", read(t, orig))
	}
	mustRun(t, root, "verify")

	// A mirror edit that does not parse is set aside and reported.
	os.WriteFile(mirror, []byte("package plugin;func {"), 0o644)
	if out := mustRun(t, root, "sync"); !strings.Contains(out, "warning: "+rel) {
		t.Errorf("no warning for a bad mirror edit:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, ".laconic", "rejected", rel+copyExt)); err != nil {
		t.Error("bad mirror edit was not saved")
	}
	mustRun(t, root, "verify")
	os.Remove(orig)
	mustRun(t, root, "sync")
	if _, err := os.Stat(mirror); err == nil {
		t.Error("mirror of a deleted file was left behind")
	}
	mustRun(t, root, "verify")
}

// With "shortNames" on, the mirror gets smaller still and restores exactly,
// and an edit made through a short form reaches the original under the name
// it stands for.
func TestShortNames(t *testing.T) {
	root, files := copyRepo(t)
	size := func() (n int) {
		for _, rel := range files {
			n += len(read(t, root, ".laconic", "mirror", rel+copyExt))
		}
		return n
	}
	mustRun(t, root, "init")
	plain := size()
	if err := os.WriteFile(filepath.Join(root, "laconic.json"), []byte(`{"plugins":["go"],"shortNames":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := mustRun(t, root, "init"); !strings.Contains(out, "served unchanged: 0 file(s)") {
		t.Errorf("some of our own files were not mirrored:\n%s", out)
	}
	if short := size(); short >= plain {
		t.Errorf("short names did not make the mirror smaller: %d >= %d bytes", short, plain)
	}
	mustRun(t, root, "verify")

	const rel = "internal/mirror/mirror.go"
	mirror := filepath.Join(root, ".laconic", "mirror", rel+copyExt)
	min := read(t, mirror)
	line, _, _ := bytes.Cut(min, []byte("\n"))
	pairs := strings.Fields(string(line))
	if len(pairs) < 2 || pairs[0] != "//laconic:names" {
		t.Fatalf("%s does not start with its names: %q", rel, line)
	}
	short, long, _ := strings.Cut(pairs[1], "=")
	edited := append(bytes.TrimRight(min, "\n"), ";func laconicProbe()any{return "+short+"}\n"...)
	os.WriteFile(mirror, edited, 0o644)
	if out := mustRun(t, root, "sync"); !strings.Contains(out, "merged from mirror: "+rel) {
		t.Fatalf("sync after mirror edit:\n%s", out)
	}
	if want := "func laconicProbe() any { return " + long + " }"; !bytes.Contains(read(t, root, rel), []byte(want)) {
		t.Errorf("the original lacks %q", want)
	}
	// The copy made after the edit shows the name as it did before.
	if next, _, _ := bytes.Cut(read(t, mirror), []byte("\n")); !strings.Contains(string(next)+" ", " "+pairs[1]+" ") {
		t.Errorf("%s no longer has %s: %q", rel, pairs[1], next)
	}
	mustRun(t, root, "verify")
}

// The hook command, as Claude Code runs it: the event comes in on standard
// input and the answer goes out as JSON.
func TestHookCommand(t *testing.T) {
	root, _ := copyRepo(t)
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	hook := func(event, in string) (string, int) {
		cmd := exec.Command(bin, "hook", event)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR="+root, "LACONIC_OFF=", "CLAUDE_ENV_FILE=")
		cmd.Stdin = strings.NewReader(in)
		out, _ := cmd.Output()
		return string(out), cmd.ProcessState.ExitCode()
	}
	out, code := hook("session-start", `{"cwd":"`+root+`","source":"startup"}`)
	if code != 0 || !strings.Contains(out, `"hookEventName":"SessionStart"`) {
		t.Fatalf("session-start: exit %d, %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, "laconic.json")); err == nil {
		t.Error("the hook wrote laconic.json")
	}
	mustRun(t, root, "verify")

	const rel = "plugin/plugin.go"
	copy := filepath.Join(root, ".laconic", "mirror", rel+copyExt)
	out, code = hook("pre-tool-use", `{"tool_name":"Read","tool_input":{"file_path":"`+filepath.Join(root, rel)+`"}}`)
	if code != 0 || !strings.Contains(out, `"file_path":"`+copy+`"`) {
		t.Fatalf("pre-tool-use: exit %d, %q", code, out)
	}

	// A long file opens as its outline, and a part of it is a part of the copy.
	const long = "internal/hook/hook_test.go"
	outline := filepath.Join(root, ".laconic", "outline", long+".txt")
	out, code = hook("pre-tool-use", `{"tool_name":"Read","tool_input":{"file_path":"`+filepath.Join(root, long)+`"}}`)
	if code != 0 || !strings.Contains(out, `"file_path":"`+outline+`"`) || !strings.Contains(out, "outline") {
		t.Fatalf("pre-tool-use, a long file: exit %d, %q", code, out)
	}
	if text := string(read(t, outline)); !strings.HasPrefix(text, "1: package hook\n") || !regexp.MustCompile(`(?m)^\d+\.\.\d+: func TestSessionStartSetsUpTheMirror\(t\*testing\.T\)$`).MatchString(text) {
		t.Errorf("the outline:\n%.300s", text)
	}
	out, code = hook("pre-tool-use", `{"tool_name":"Read","tool_input":{"file_path":"`+filepath.Join(root, long)+`","offset":40,"limit":20}}`)
	if code != 0 || !strings.Contains(out, `"file_path":"`+filepath.Join(root, ".laconic", "mirror", long+copyExt)+`"`) {
		t.Fatalf("pre-tool-use, a part of a long file: exit %d, %q", code, out)
	}

	// A search is sent to the copies with a pattern that allows for their
	// spelling, and what it finds is laid out by file, with the lines a
	// declaration spans.
	mirrored := filepath.Join(root, ".laconic", "mirror")
	out, code = hook("pre-tool-use", `{"cwd":"`+root+`","tool_name":"Grep","tool_input":{"pattern":"func Register\\(p Plugin\\) \\{","output_mode":"content"}}`)
	if code != 0 || !strings.Contains(out, `"path":"`+mirrored+`"`) || !strings.Contains(out, `"pattern":"func ?Register\\(p ?Plugin\\) ?\\{"`) {
		t.Fatalf("pre-tool-use, a search: exit %d, %q", code, out)
	}
	at := 0
	for i, line := range strings.Split(string(read(t, copy)), "\n") {
		if strings.HasPrefix(line, "func Register(p Plugin){") {
			at = i + 1
		}
	}
	out, code = hook("post-tool-use", fmt.Sprintf(`{"cwd":%q,"tool_name":"Grep","tool_input":{"pattern":"x","path":%q,"output_mode":"content"},`+
		`"tool_response":{"mode":"content","content":".laconic/mirror/plugin/plugin.go.lc:%d:func Register(p Plugin){"}}`, root, mirrored, at))
	if code != 0 || at == 0 || !regexp.MustCompile(fmt.Sprintf(`"content":"plugin/plugin\.go\\n%d\.\.\d+:func Register\(p Plugin\)\{"`, at)).MatchString(out) {
		t.Fatalf("post-tool-use, a search: exit %d, line %d, %q", code, at, out)
	}

	// An edit of the copy, as the Edit tool leaves it, reaches the original.
	min := read(t, copy)
	os.WriteFile(copy, append(bytes.TrimRight(min, "\n"), "\nfunc hooked()int{return 1}\n"...), 0o644)
	out, code = hook("post-tool-use", `{"tool_name":"Edit","tool_input":{"file_path":"`+copy+`"}}`)
	// The agent is told in a few words that the file has the change.
	if code != 0 || !strings.Contains(out, `"additionalContext":"laconic: `+rel+` is updated."`) {
		t.Fatalf("post-tool-use: exit %d, %q", code, out)
	}
	if !bytes.Contains(read(t, root, rel), []byte("\n\nfunc hooked() int { return 1 }\n")) {
		t.Errorf("the original lacks the new function:\n%s", read(t, root, rel))
	}
	mustRun(t, root, "verify")

	// A search of the source files is sent to the copies, and a search
	// tool that honours .gitignore finds them there, by the filters the
	// hook hands back: a copy has an ending of its own.
	for _, filters := range []string{`"glob":"*.go"`, `"type":"go"`, `"type":"go","glob":"plugin/** !*_test.go"`, `"glob":"*.{go,md}"`, `"glob":"plugin/*.go"`} {
		out, code = hook("pre-tool-use", `{"cwd":"`+root+`","tool_name":"Grep","tool_input":{"pattern":"func hooked",`+filters+`}}`)
		var answer struct {
			HookSpecificOutput struct {
				UpdatedInput map[string]any `json:"updatedInput"`
			} `json:"hookSpecificOutput"`
		}
		in := answer.HookSpecificOutput.UpdatedInput
		if err := json.Unmarshal([]byte(out), &answer); err == nil {
			in = answer.HookSpecificOutput.UpdatedInput
		}
		if code != 0 || in["path"] != filepath.Join(root, ".laconic", "mirror") {
			t.Fatalf("pre-tool-use Grep with %s: exit %d, %q", filters, code, out)
		}
		rg, err := exec.LookPath("rg")
		if err != nil {
			continue
		}
		// As Claude Code calls it: a pattern to each --glob.
		args := []string{"-n", "--hidden"}
		if kind, _ := in["type"].(string); kind != "" {
			args = append(args, "--type", kind)
		}
		glob, _ := in["glob"].(string)
		for _, pattern := range strings.Fields(glob) {
			args = append(args, "--glob", pattern)
		}
		found, _ := exec.Command(rg, append(args, "func hooked", in["path"].(string))...).Output()
		if !strings.Contains(string(found), "plugin.go"+copyExt+":") {
			t.Errorf("rg %v in the mirror found %q", args, found)
		}
		if all, _ := exec.Command(rg, "-l", "--hidden", "func hooked", root).Output(); strings.Contains(string(all), ".laconic") {
			t.Errorf("rg in the repository found the copies: %q", all)
		}
	}

	// The shell is not a way round to the original.
	out, code = hook("pre-tool-use", `{"cwd":"`+root+`","tool_name":"Bash","tool_input":{"command":"sed -n 1,20p `+rel+`"}}`)
	if code != 0 || !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("pre-tool-use Bash: exit %d, %q", code, out)
	}
	if out, code = hook("pre-tool-use", `{"cwd":"`+root+`","tool_name":"Bash","tool_input":{"command":"go build ./... && go vet ./plugin"}}`); code != 0 || out != "" {
		t.Fatalf("pre-tool-use Bash, a build: exit %d, %q", code, out)
	}

	if _, code := hook("no-such-event", `{}`); code == 0 {
		t.Error("an unknown event was accepted")
	}
}

// In the shell commands of a session git shows source files in compact form:
// the session start makes laconic git's filter, through the file Claude Code
// runs before each command. Outside the session git shows what it always did.
func TestGitShowsTheCompactForm(t *testing.T) {
	root, _ := copyRepo(t)
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-q", "-m", "one")

	// The binary is at a path that has to be quoted twice over: for the
	// shell that runs the file, and for the one git runs its filter with.
	odd := filepath.Join(t.TempDir(), "it's here", "la conic")
	if err := os.MkdirAll(filepath.Dir(odd), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(odd, read(t, bin), 0o755); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(t.TempDir(), "env.sh")
	hook := func(event, in string) string {
		t.Helper()
		cmd := exec.Command(odd, "hook", event)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR="+root, "LACONIC_OFF=", "CLAUDE_ENV_FILE="+envFile)
		cmd.Stdin = strings.NewReader(in)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("hook %s: %v", event, err)
		}
		return string(out)
	}
	if out := hook("session-start", `{"cwd":"`+root+`","source":"startup"}`); !strings.Contains(out, "`git diff`, `git show`") {
		t.Fatalf("session-start: %q", out)
	}
	// session runs a shell command as Claude Code does in the session.
	session := func(script string, env ...string) string {
		t.Helper()
		cmd := exec.Command("sh", "-c", `. "$1"; `+script, "sh", envFile)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return string(out)
	}

	const rel = "plugin/plugin.go"
	edited := append(read(t, root, rel), "\n// added is new.\nfunc added() int {\n\treturn 42 // the answer\n}\n"...)
	if err := os.WriteFile(filepath.Join(root, rel), edited, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := session("git diff"); !strings.Contains(got, "\n+func added()int{\n+return 42}\n") || strings.Contains(got, "the answer") || strings.Contains(got, "\t") {
		t.Errorf("git diff in the session:\n%s", got)
	}
	if got := git("diff"); !strings.Contains(got, "\n+\treturn 42 // the answer\n") {
		t.Errorf("git diff outside the session:\n%s", got)
	}
	git("commit", "-q", "-am", "two")
	for _, script := range []string{"git show", "git log -p -1", "git blame " + rel, "git diff HEAD~1"} {
		if got := session(script); !strings.Contains(got, "func added()int{") || strings.Contains(got, "the answer") {
			t.Errorf("%s in the session:\n%s", script, got)
		}
	}
	// Settings git already had from the environment are still there.
	if got := session("git config --get core.quotepath; git diff HEAD~1", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.quotepath", "GIT_CONFIG_VALUE_0=off"); !strings.HasPrefix(got, "off\n") || !strings.Contains(got, "+return 42}") {
		t.Errorf("with a setting of the user's:\n%s", got)
	}
	// The filter is this repository's. The shell of the session may get
	// to another one, or to another work tree of this one. Their files the
	// agent reads as they are, so git shows them as they are: a diff there
	// is of the real text, and can be kept as a patch.
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "a.go"), []byte("package a\n\nfunc F() int {\n\treturn 1 // one\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(t.TempDir(), "tree")
	git("worktree", "add", "-q", tree, "HEAD")
	for dir, script := range map[string]string{
		other: "git init -q . && git add a.go && git -c user.name=t -c user.email=t@example.com commit -q -m one && sed -i.bak 's/return 1/return 2/' a.go && git diff",
		tree:  "echo '// here too' >> " + rel + " && git diff",
	} {
		cmd := exec.Command("sh", "-c", `. "$1"; `+script, "sh", envFile)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		if got := string(out); !strings.Contains(got, "\n+\treturn 2 // one\n") && !strings.Contains(got, "\n+// here too\n") {
			t.Errorf("git diff in %s, which is not the session's repository:\n%s", dir, got)
		}
	}
	// And the shell guard lets through what the filter covers.
	if out := hook("pre-tool-use", `{"cwd":"`+root+`","tool_name":"Bash","tool_input":{"command":"git diff HEAD~1 && git show"}}`); out != "" {
		t.Errorf("pre-tool-use Bash, git diff: %q", out)
	}
	if out := hook("pre-tool-use", `{"cwd":"`+root+`","tool_name":"Bash","tool_input":{"command":"git show HEAD:`+rel+`"}}`); !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Errorf("pre-tool-use Bash, a file as a commit holds it: %q", out)
	}
}

// The Claude Code plugin in ../claude: its files parse, agree on a version
// and call only hook events the binary knows.
func TestPluginFiles(t *testing.T) {
	load := func(v any, parts ...string) {
		t.Helper()
		if err := json.Unmarshal(read(t, parts...), v); err != nil {
			t.Fatalf("%s: %v", filepath.Join(parts...), err)
		}
	}
	var market struct {
		Name    string
		Plugins []struct{ Name, Source string }
	}
	load(&market, "..", ".claude-plugin", "marketplace.json")
	if len(market.Plugins) != 1 || market.Plugins[0].Name != "laconic" || market.Plugins[0].Source != "./claude" {
		t.Fatalf("marketplace.json: %+v", market)
	}
	var manifest struct{ Name, Version string }
	load(&manifest, "..", "claude", ".claude-plugin", "plugin.json")
	wrapper := string(read(t, "..", "claude", "scripts", "laconic"))
	if manifest.Name != "laconic" || manifest.Version == "" || !strings.Contains(wrapper, "\nversion="+manifest.Version+"\n") {
		t.Errorf("plugin.json says version %q; scripts/laconic does not", manifest.Version)
	}
	var hooks struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct{ Type, Command string }
		}
	}
	load(&hooks, "..", "claude", "hooks", "hooks.json")
	events := map[string]string{"SessionStart": "session-start", "PreToolUse": "pre-tool-use", "PostToolUse": "post-tool-use", "PostToolUseFailure": "post-tool-use-failure"}
	if len(hooks.Hooks) != len(events) {
		t.Errorf("hooks.json has %d events, want %d", len(hooks.Hooks), len(events))
	}
	// Every tool the hook code answers for must be sent to it.
	tools := map[string]string{"PreToolUse": "Read|Edit|Write|Grep|Bash", "PostToolUse": "Edit|Write|Glob|Grep|Bash", "PostToolUseFailure": "Bash"}
	for event, groups := range hooks.Hooks {
		if want := tools[event]; len(groups) != 1 || groups[0].Matcher != want {
			t.Errorf("%s is asked for %+v, want the tools %q", event, groups, want)
		}
		for _, g := range groups {
			for _, h := range g.Hooks {
				if want := `"${CLAUDE_PLUGIN_ROOT}/scripts/laconic" hook ` + events[event]; h.Type != "command" || h.Command != want {
					t.Errorf("%s runs %q, want %q", event, h.Command, want)
				}
			}
		}
	}
}

// The plugin's wrapper runs the binary it is given, and without any binary
// it lets the session go on.
func TestPluginWrapper(t *testing.T) {
	wrapper, _ := filepath.Abs(filepath.Join("..", "claude", "scripts", "laconic"))
	root, _ := copyRepo(t)
	cmd := exec.Command(wrapper, "-C", root, "init")
	cmd.Env = append(os.Environ(), "LACONIC_BIN="+bin)
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "served unchanged: 0 file(s)") {
		t.Fatalf("wrapper with LACONIC_BIN: %v\n%s", err, out)
	}
	// Nothing to download with and nothing to build with.
	cmd = exec.Command(wrapper, "hook", "session-start")
	cmd.Env = []string{"PATH=" + t.TempDir(), "HOME=" + t.TempDir()}
	cmd.Stdin = strings.NewReader(`{}`)
	out, err := cmd.Output()
	if err != nil || !strings.Contains(string(out), `"systemMessage"`) || !json.Valid(out) {
		t.Errorf("wrapper without a binary: %v, %q", err, out)
	}
	cmd = exec.Command(wrapper, "hook", "pre-tool-use")
	cmd.Env = []string{"PATH=" + t.TempDir(), "HOME=" + t.TempDir()}
	if out, err := cmd.Output(); err != nil || len(out) != 0 {
		t.Errorf("wrapper without a binary, another event: %v, %q", err, out)
	}
}

// Without LACONIC_BIN the wrapper fetches the release build for this
// machine, checks it against the release's checksums, and keeps it.
func TestPluginWrapperDownloads(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the wrapper is a POSIX shell script")
	}
	wrapper, _ := filepath.Abs(filepath.Join("..", "claude", "scripts", "laconic"))
	version := regexp.MustCompile(`(?m)^version=(.*)$`).FindSubmatch(read(t, wrapper))[1]
	name := "laconic_" + runtime.GOOS + "_" + runtime.GOARCH
	data := read(t, bin)

	// A PATH with what the wrapper needs, and no Go toolchain to fall back on.
	tools := t.TempDir()
	for _, tool := range []string{"sh", "curl", "uname", "tr", "awk", "cut", "sha256sum", "shasum", "chmod", "mv", "rm", "mkdir", "rmdir"} {
		if path, err := exec.LookPath(tool); err == nil {
			os.Symlink(path, filepath.Join(tools, tool))
		}
	}
	run := func(release, sum string) (string, string) {
		dir := filepath.Join(release, "v"+string(version))
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, name), data, 0o755)
		os.WriteFile(filepath.Join(dir, "checksums.txt"), []byte(sum+"  "+name+"\n"), 0o644)
		cache := t.TempDir()
		cmd := exec.Command(wrapper, "hook", "session-start")
		cmd.Env = []string{"PATH=" + tools, "HOME=" + t.TempDir(), "XDG_CACHE_HOME=" + cache, "LACONIC_RELEASES=file://" + release, "LACONIC_OFF=1"}
		cmd.Stdin = strings.NewReader(`{}`)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("wrapper: %v", err)
		}
		return string(out), filepath.Join(cache, "laconic", "laconic-"+string(version))
	}
	sum := sha256.Sum256(data)
	out, kept := run(t.TempDir(), hex.EncodeToString(sum[:]))
	if got, err := os.ReadFile(kept); err != nil || !bytes.Equal(got, data) || out != "" {
		t.Errorf("a good download was not kept and run: %v, output %q", err, out)
	}
	out, kept = run(t.TempDir(), strings.Repeat("0", 64))
	if _, err := os.Stat(kept); err == nil || !strings.Contains(out, "systemMessage") {
		t.Errorf("a download with the wrong checksum was kept; output %q", out)
	}
}
