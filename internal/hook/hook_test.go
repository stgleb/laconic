package hook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/stgleb/laconic/plugins/golang"
)

const src = "// Package a is a test.\npackage a\n\n// F returns one.\nfunc F() int {\n\treturn 1 // one\n}\n"

const compact = "package a\nfunc F()int{return 1}\n"

// repo makes a git repository holding the given files and points the hooks
// at it.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	for rel, text := range files {
		write(t, filepath.Join(root, rel), text)
	}
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	t.Setenv("LACONIC_OFF", "")
	return root
}

func write(t *testing.T, path, text string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// run sends one event and returns the answer, nil if there was none.
func run(t *testing.T, event string, in map[string]any) map[string]any {
	t.Helper()
	data, _ := json.Marshal(in)
	var out bytes.Buffer
	if err := Run(event, bytes.NewReader(data), &out); err != nil {
		t.Fatalf("%s: %v", event, err)
	}
	if out.Len() == 0 {
		return nil
	}
	var answer map[string]any
	if err := json.Unmarshal(out.Bytes(), &answer); err != nil {
		t.Fatalf("%s wrote %q: %v", event, out.String(), err)
	}
	return answer
}

// part returns the event-specific part of an answer.
func part(t *testing.T, answer map[string]any) map[string]any {
	t.Helper()
	s, _ := answer["hookSpecificOutput"].(map[string]any)
	if s == nil {
		t.Fatalf("no hookSpecificOutput in %v", answer)
	}
	return s
}

func tool(name string, input map[string]any) map[string]any {
	return map[string]any{"tool_name": name, "tool_input": input}
}

func TestSessionStartSetsUpTheMirror(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	s := part(t, run(t, "session-start", map[string]any{"cwd": root}))
	if got := read(t, filepath.Join(root, ".laconic/mirror/a.go")); got != compact {
		t.Errorf("mirror copy = %q", got)
	}
	if exists(filepath.Join(root, "laconic.json")) {
		t.Error("laconic.json was written")
	}
	note, _ := s["additionalContext"].(string)
	if s["hookEventName"] != "SessionStart" || !strings.Contains(note, filepath.Join(root, ".laconic", "mirror")) {
		t.Errorf("answer = %v", s)
	}
}

func TestSessionStartLeavesOtherFoldersAlone(t *testing.T) {
	noGo := repo(t, map[string]string{"notes.txt": "hi"})
	if answer := run(t, "session-start", map[string]any{"cwd": noGo}); answer != nil || exists(filepath.Join(noGo, ".laconic")) {
		t.Errorf("a repository without Go files: answer %v", answer)
	}
	plain := t.TempDir() // not a git repository
	write(t, filepath.Join(plain, "a.go"), src)
	t.Setenv("CLAUDE_PROJECT_DIR", plain)
	if answer := run(t, "session-start", map[string]any{"cwd": plain}); answer != nil || exists(filepath.Join(plain, ".laconic")) {
		t.Errorf("outside git: answer %v", answer)
	}
	off := repo(t, map[string]string{"a.go": src})
	t.Setenv("LACONIC_OFF", "1")
	if answer := run(t, "session-start", map[string]any{"cwd": off}); answer != nil || exists(filepath.Join(off, ".laconic")) {
		t.Errorf("switched off: answer %v", answer)
	}
}

func TestReadIsPointedAtTheMirrorCopy(t *testing.T) {
	root := repo(t, map[string]string{"x/a.go": src, "notes.txt": "hi"})
	mirror := filepath.Join(root, ".laconic/mirror/x/a.go")
	s := part(t, run(t, "pre-tool-use", tool("Read", map[string]any{"file_path": filepath.Join(root, "x/a.go"), "allow_large": true, "offset": 0.0})))
	in, _ := s["updatedInput"].(map[string]any)
	if in["file_path"] != mirror || in["allow_large"] != true {
		t.Errorf("updatedInput = %v", in)
	}
	if note, _ := s["additionalContext"].(string); !strings.Contains(note, mirror) {
		t.Errorf("the note does not name the copy: %q", note)
	}
	if _, decided := s["permissionDecision"]; decided {
		t.Error("the hook decided the permission; that is the user's")
	}
	if read(t, mirror) != compact {
		t.Errorf("mirror copy = %q", read(t, mirror))
	}

	// The original changed behind the mirror's back: the copy served is current.
	write(t, filepath.Join(root, "x/a.go"), strings.Replace(src, "return 1", "return 2", 1))
	run(t, "pre-tool-use", tool("Read", map[string]any{"file_path": filepath.Join(root, "x/a.go")}))
	if !strings.Contains(read(t, mirror), "return 2") {
		t.Errorf("stale copy served: %q", read(t, mirror))
	}

	for _, path := range []string{filepath.Join(root, "notes.txt"), mirror, filepath.Join(root, "missing.go"), "/etc/hostname"} {
		if answer := run(t, "pre-tool-use", tool("Read", map[string]any{"file_path": path})); answer != nil {
			t.Errorf("Read %s: answer %v", path, answer)
		}
	}
}

// A Read with an offset or a limit asks for lines of the real file: the
// numbers come from Grep or from the compiler, and mean nothing in the copy.
func TestReadOfARangeGetsTheRealFile(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	for _, in := range []map[string]any{
		{"offset": 3.0},
		{"limit": 2.0},
		{"offset": 3.0, "limit": 2.0},
	} {
		in["file_path"] = filepath.Join(root, "a.go")
		if answer := run(t, "pre-tool-use", tool("Read", in)); answer != nil {
			t.Errorf("Read %v: answer %v", in, answer)
		}
	}

	// Also a range that takes in the whole file: an agent that asks for
	// one wants the file as it is, and would only find another way to it.
	for _, in := range []map[string]any{
		{"offset": 1.0, "limit": 2000.0},
		{"limit": float64(strings.Count(src, "\n"))},
	} {
		in["file_path"] = filepath.Join(root, "a.go")
		if answer := run(t, "pre-tool-use", tool("Read", in)); answer != nil {
			t.Errorf("Read %v: answer %v", in, answer)
		}
	}
}

// big is a Go file whose compact copy is larger than a Read returns whole.
func big() string {
	var b strings.Builder
	b.WriteString("package a\n")
	for i := 0; b.Len() < 4*maxWhole; i++ {
		fmt.Fprintf(&b, "\n// F%d returns its number.\nfunc F%d() int {\n\treturn %d\n}\n", i, i, i)
	}
	return b.String()
}

// A copy too large to be read in one piece is not served: the agent would
// page through it by line numbers that are not those of the file.
func TestLargeFileIsServedAsItIs(t *testing.T) {
	root := repo(t, map[string]string{"big.go": big(), "a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	path := filepath.Join(root, "big.go")
	if n := len(read(t, filepath.Join(root, ".laconic/mirror/big.go"))); n <= maxWhole {
		t.Fatalf("the copy is %d bytes, too small for this test", n)
	}
	if answer := run(t, "pre-tool-use", tool("Read", map[string]any{"file_path": path})); answer != nil {
		t.Errorf("Read: answer %v", answer)
	}
	// What the agent read whole it may write whole.
	if answer := run(t, "pre-tool-use", tool("Write", map[string]any{"file_path": path, "content": "package a\n"})); answer != nil {
		t.Errorf("Write: answer %v", answer)
	}
	// The mirror still holds it, and an edit of the original keeps it current.
	write(t, path, strings.Replace(big(), "return 7\n", "return 70\n", 1))
	run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": path}))
	if !strings.Contains(read(t, filepath.Join(root, ".laconic/mirror/big.go")), "func F7()int{return 70}") {
		t.Error("the copy of the large file was not rebuilt")
	}
}

func TestWriteOverAMirroredFileIsRefused(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	s := part(t, run(t, "pre-tool-use", tool("Write", map[string]any{"file_path": filepath.Join(root, "a.go"), "content": "package a\n"})))
	if why, _ := s["permissionDecisionReason"].(string); s["permissionDecision"] != "deny" || !strings.Contains(why, filepath.Join(root, ".laconic/mirror/a.go")) {
		t.Errorf("answer = %v", s)
	}
	if answer := run(t, "pre-tool-use", tool("Write", map[string]any{"file_path": filepath.Join(root, "new.go"), "content": "package a\n"})); answer != nil {
		t.Errorf("a new file: answer %v", answer)
	}
}

func TestEditOfTheCopyReachesTheOriginal(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := filepath.Join(root, ".laconic/mirror/a.go")
	write(t, mirror, strings.Replace(compact, "return 1", "return 1+1", 1)) // what the Edit tool did
	s := part(t, run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": mirror})))
	if want := strings.Replace(src, "return 1 // one", "return 1 + 1 // one", 1); read(t, filepath.Join(root, "a.go")) != want {
		t.Errorf("original = %q", read(t, filepath.Join(root, "a.go")))
	}
	if note, _ := s["additionalContext"].(string); s["hookEventName"] != "PostToolUse" || !strings.Contains(note, "a.go") {
		t.Errorf("answer = %v", s)
	}
}

func TestEditThatDoesNotParseIsReported(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := filepath.Join(root, ".laconic/mirror/a.go")
	write(t, mirror, "package a\nfunc F()int{return 1\n")
	answer := run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": mirror}))
	if why, _ := answer["reason"].(string); answer["decision"] != "block" || !strings.Contains(why, "a.go") {
		t.Errorf("answer = %v", answer)
	}
	if read(t, filepath.Join(root, "a.go")) != src || read(t, mirror) != compact {
		t.Errorf("original %q, copy %q", read(t, filepath.Join(root, "a.go")), read(t, mirror))
	}
}

// The original changed behind the agent's back, by a formatter or a shell
// command, and then the agent edited the copy it had read before.
func TestEditOfAStaleCopyIsReported(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := filepath.Join(root, ".laconic/mirror/a.go")
	changed := strings.Replace(src, "return 1", "return 7", 1)
	write(t, filepath.Join(root, "a.go"), changed)
	write(t, mirror, "package a\nfunc F()int{return 2}\n")
	answer := run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": mirror}))
	why, _ := answer["reason"].(string)
	if answer["decision"] != "block" || !strings.Contains(why, "original changed") || !strings.Contains(why, "Read") || strings.Contains(why, "parse") {
		t.Errorf("answer = %v", answer)
	}
	if read(t, filepath.Join(root, "a.go")) != changed || read(t, mirror) != "package a\nfunc F()int{return 7}\n" {
		t.Errorf("original %q, copy %q", read(t, filepath.Join(root, "a.go")), read(t, mirror))
	}
}

func TestNewFileWrittenAsACopyBecomesAnOriginal(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := filepath.Join(root, ".laconic/mirror/x/b.go")
	write(t, mirror, "package x\nfunc G()int{return 2}\n")
	s := part(t, run(t, "post-tool-use", tool("Write", map[string]any{"file_path": mirror})))
	if want := "package x\n\nfunc G() int { return 2 }\n"; read(t, filepath.Join(root, "x/b.go")) != want {
		t.Errorf("new original = %q", read(t, filepath.Join(root, "x/b.go")))
	}
	if note, _ := s["additionalContext"].(string); !strings.Contains(note, "x/b.go") {
		t.Errorf("answer = %v", s)
	}
	if read(t, mirror) != "package x\nfunc G()int{return 2}\n" {
		t.Errorf("copy = %q", read(t, mirror))
	}
}

func TestEditOfAnOriginalRefreshesItsCopy(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	write(t, filepath.Join(root, "a.go"), strings.Replace(src, "return 1", "return 3", 1))
	if answer := run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": filepath.Join(root, "a.go")})); answer != nil {
		t.Errorf("answer = %v", answer)
	}
	if got := read(t, filepath.Join(root, ".laconic/mirror/a.go")); !strings.Contains(got, "return 3") {
		t.Errorf("copy = %q", got)
	}
}

func TestGlobLeavesTheMirrorOut(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	found := map[string]any{"filenames": []any{"a.go", ".laconic/mirror/a.go", "x/.laconic/mirror/b.go"},
		"durationMs": 3.0, "numFiles": 3.0, "truncated": false, "totalMatches": 3.0, "countIsComplete": true}
	in := tool("Glob", map[string]any{"pattern": "**/*.go"})
	in["tool_response"] = found
	out, _ := part(t, run(t, "post-tool-use", in))["updatedToolOutput"].(map[string]any)
	if names, _ := out["filenames"].([]any); len(names) != 1 || names[0] != "a.go" || out["numFiles"] != 1.0 || out["totalMatches"] != 1.0 || out["durationMs"] != 3.0 {
		t.Errorf("updatedToolOutput = %v", out)
	}
	// Asked for by name, the mirror is shown.
	in = tool("Glob", map[string]any{"pattern": ".laconic/mirror/**/*.go"})
	in["tool_response"] = found
	if answer := run(t, "post-tool-use", in); answer != nil {
		t.Errorf("answer = %v", answer)
	}
}
