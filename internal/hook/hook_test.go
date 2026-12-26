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

const compact = "package a\nfunc F()int{\nreturn 1}\n"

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
	t.Setenv("CLAUDE_ENV_FILE", "") // a test that wants git set up names one
	return root
}

// copyPath returns where the mirror copy of rel is.
func copyPath(root, rel string) string {
	return filepath.Join(root, ".laconic/mirror", rel) + ".lc"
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

// went reports whether the answer after an Edit or a Write is the word that
// the change is in the file named, and nothing else.
func went(answer map[string]any, name string) bool {
	s, _ := answer["hookSpecificOutput"].(map[string]any)
	return len(answer) == 1 && len(s) == 2 && s["additionalContext"] == "laconic: "+name+" is updated."
}

func TestSessionStartSetsUpTheMirror(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	s := part(t, run(t, "session-start", map[string]any{"cwd": root}))
	if got := read(t, copyPath(root, "a.go")); got != compact {
		t.Errorf("mirror copy = %q", got)
	}
	if exists(filepath.Join(root, "laconic.json")) {
		t.Error("laconic.json was written")
	}
	note, _ := s["additionalContext"].(string)
	if s["hookEventName"] != "SessionStart" || !strings.Contains(note, "compact") {
		t.Errorf("answer = %v", s)
	}
	// The note says what a copy looks like, and an agent writes the text
	// of an Edit by it.
	if !strings.Contains(note, "one statement to a line") || strings.Contains(note, "several statements") {
		t.Errorf("the note does not describe the copies as they are: %q", note)
	}
	// It says how to read no more than is needed: by the lines a search
	// and an outline give. An agent that was not told read windows of 200
	// lines and whole files, as it does where lines hold half the code.
	for _, part := range []string{"outline", "first..last", "offset and limit", copyPath(root, "<same relative path>"), "new file at its normal path"} {
		if !strings.Contains(note, part) {
			t.Errorf("the note does not say %q: %q", part, note)
		}
	}
	// Every session pays for this note: it is kept short.
	if n := len(note) - len(root); n > 800 {
		t.Errorf("the note is %d characters without the path", n)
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
	mirror := copyPath(root, "x/a.go")
	s := part(t, run(t, "pre-tool-use", tool("Read", map[string]any{"file_path": filepath.Join(root, "x/a.go"), "allow_large": true, "offset": 0.0})))
	in, _ := s["updatedInput"].(map[string]any)
	if in["file_path"] != mirror || in["allow_large"] != true {
		t.Errorf("updatedInput = %v", in)
	}
	// An Edit has to name the copy: Claude Code looks for the text to
	// replace in the file the agent names, before any hook is asked. So
	// each Read says where the copy is, in a line. It also says that the
	// copy is read by now: an agent that was not told read it again by
	// its own path before the Edit, and paid for the file twice.
	if note, _ := s["additionalContext"].(string); !strings.Contains(note, mirror) || !strings.Contains(note, "no other Read") || len(note) > len(mirror)+60 {
		t.Errorf("note = %q", note)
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

// A part of a file is a part of its copy. The agent never gets lines of the
// real file, and the line numbers it has are the ones Read and Grep showed
// it, which are the copy's.
func TestReadOfARangeGetsTheCopy(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := copyPath(root, "a.go")
	for _, in := range []map[string]any{
		{"offset": 2.0},
		{"limit": 1.0},
		{"offset": 2.0, "limit": 1.0},
	} {
		in["file_path"] = filepath.Join(root, "a.go")
		s := part(t, run(t, "pre-tool-use", tool("Read", in)))
		got, _ := s["updatedInput"].(map[string]any)
		if got["file_path"] != mirror || got["offset"] != in["offset"] || got["limit"] != in["limit"] {
			t.Errorf("Read %v: updatedInput %v", in, got)
		}
	}
}

// big is a Go file whose compact copy is larger than a Read returns whole.
func big() string {
	var b strings.Builder
	b.WriteString("package a\n")
	for i := 0; b.Len() < 1<<20; i++ {
		fmt.Fprintf(&b, "\n// F%d returns its number.\nfunc F%d() int {\n\treturn %d\n}\n", i, i, i)
	}
	return b.String()
}

// A copy too large for one Read is served all the same: Read gives it in
// pages of its own lines, and a page is asked for by the copy's numbers.
func TestLargeFileIsServedFromItsCopy(t *testing.T) {
	root := repo(t, map[string]string{"big.go": big()})
	run(t, "session-start", map[string]any{"cwd": root})
	path, mirror := filepath.Join(root, "big.go"), copyPath(root, "big.go")
	if n := len(read(t, mirror)); n < 256<<10 {
		t.Fatalf("the copy is %d bytes, too small for this test", n)
	}
	for _, in := range []map[string]any{{}, {"offset": 2000.0, "limit": 2000.0}} {
		in["file_path"] = path
		s := part(t, run(t, "pre-tool-use", tool("Read", in)))
		if got, _ := s["updatedInput"].(map[string]any); got["file_path"] != mirror || got["offset"] != in["offset"] {
			t.Errorf("Read %v: updatedInput %v", in, got)
		}
	}
}

// long is a Go file of 40 functions of a dozen lines.
func long() string {
	var b strings.Builder
	b.WriteString("// Package a is long.\npackage a\n")
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&b, "\n// F%d adds.\nfunc F%d(n int) int {\n", i, i)
		for j := 0; j < 10; j++ {
			fmt.Fprintf(&b, "\tn += %d\n", j)
		}
		b.WriteString("\treturn n\n}\n")
	}
	return b.String()
}

// An agent that opens a long file to find one function in it pays for all
// of it; in the sessions that were measured, whole reads of long files were
// the largest part of what was read. A Read of a long file with no limit is
// answered with the file's outline: what it declares, and on which lines.
// The agent reads those lines. A Read with a limit gets the copy, as before.
func TestALongFileOpensAsAnOutline(t *testing.T) {
	root := repo(t, map[string]string{"x/long.go": long(), "a.go": src})
	run(t, "session-start", map[string]any{"cwd": root, "session_id": "s"})
	path, mirror := filepath.Join(root, "x/long.go"), copyPath(root, "x/long.go")
	outline := filepath.Join(root, ".laconic/outline/x/long.go.txt")
	if n := strings.Count(read(t, mirror), "\n"); n != 481 {
		t.Fatalf("the copy has %d lines", n)
	}
	ask := func(in map[string]any) (file any, note string) {
		t.Helper()
		ev := tool("Read", in)
		ev["session_id"], ev["cwd"] = "s", root
		s := part(t, run(t, "pre-tool-use", ev))
		got, _ := s["updatedInput"].(map[string]any)
		for k, v := range in {
			if k != "file_path" && got[k] != v {
				t.Errorf("Read %v: updatedInput %v", in, got)
			}
		}
		note, _ = s["additionalContext"].(string)
		return got["file_path"], note
	}
	for _, in := range []map[string]any{{"file_path": path}, {"file_path": path, "offset": 1.0}, {"file_path": mirror}, {"file_path": strings.TrimSuffix(mirror, ".lc")}} {
		os.Remove(outline)
		file, note := ask(in)
		if file != outline {
			t.Fatalf("Read %v: sent to %v", in, file)
		}
		lines := strings.Split(strings.TrimSuffix(read(t, outline), "\n"), "\n")
		if len(lines) != 41 || lines[0] != "1: package a" || lines[1] != "2..13: func F0(n int)int" || lines[40] != "470..481: func F39(n int)int" {
			t.Errorf("Read %v: the outline has %d lines:\n%s", in, len(lines), strings.Join(lines[:min(len(lines), 3)], "\n"))
		}
		// The note says what this is and how to go on: read by line, and
		// change the copy.
		if !strings.Contains(note, "outline") || !strings.Contains(note, "x/long.go") || !strings.Contains(note, "481 lines") ||
			!strings.Contains(note, "offset and limit") || !strings.Contains(note, mirror) {
			t.Errorf("Read %v: note %q", in, note)
		}
	}
	// A part of the file is a part of the copy. The outline's note named
	// the copy, so this Read brings no second note.
	for _, more := range []map[string]any{{"limit": 50.0}, {"offset": 14.0, "limit": 12.0}, {"offset": 100.0}} {
		more["file_path"] = path
		if file, note := ask(more); file != mirror || note != "" {
			t.Errorf("Read %v: sent to %v, note %q", more, file, note)
		}
	}
	// A file that is not long is read whole.
	if file, note := ask(map[string]any{"file_path": filepath.Join(root, "a.go")}); file != copyPath(root, "a.go") || !strings.Contains(note, "no other Read") {
		t.Errorf("a short file: sent to %v, note %q", file, note)
	}
	// Nor is an outline served that is not much shorter than the copy: a
	// file of two-line functions is as long as the list of them.
	write(t, filepath.Join(root, "y/flat.go"), big()[:60000])
	if file, _ := ask(map[string]any{"file_path": filepath.Join(root, "y/flat.go")}); file != copyPath(root, "y/flat.go") {
		t.Errorf("a file of short functions: sent to %v", file)
	}
	// The outline is no source file, and git does not see it.
	if out, _ := exec.Command("git", "-C", root, "status", "--porcelain", "--", ".laconic").Output(); len(out) != 0 {
		t.Errorf("git status shows %q", out)
	}
}

// The real file is changed by the merge only, which keeps its comments. A
// Write that names a source file is carried out on its copy. So is an Edit,
// if the text it replaces is in the copy; if not, the agent took it from
// somewhere else than Read, and is told where to make the change.
func TestEditAndWriteArePointedAtTheCopy(t *testing.T) {
	root := repo(t, map[string]string{"x/a.go": src, "notes.txt": "hi"})
	run(t, "session-start", map[string]any{"cwd": root})
	path, mirror := filepath.Join(root, "x/a.go"), copyPath(root, "x/a.go")

	s := part(t, run(t, "pre-tool-use", tool("Edit", map[string]any{"file_path": path, "old_string": "return 1", "new_string": "return 2", "replace_all": false})))
	in, _ := s["updatedInput"].(map[string]any)
	if in["file_path"] != mirror || in["old_string"] != "return 1" || in["new_string"] != "return 2" || in["replace_all"] != false {
		t.Errorf("Edit: updatedInput = %v", in)
	}
	if _, decided := s["permissionDecision"]; decided {
		t.Error("the hook decided the permission; that is the user's")
	}

	for _, old := range []string{"// F returns one.", "\treturn 1 // one\n", "a"} { // in the real file only; more than once in the copy
		s = part(t, run(t, "pre-tool-use", tool("Edit", map[string]any{"file_path": path, "old_string": old, "new_string": "x"})))
		if why, _ := s["permissionDecisionReason"].(string); s["permissionDecision"] != "deny" || !strings.Contains(why, mirror) {
			t.Errorf("Edit of %q: answer %v", old, s)
		}
	}
	s = part(t, run(t, "pre-tool-use", tool("Edit", map[string]any{"file_path": path, "old_string": "a", "new_string": "x", "replace_all": true})))
	if in, _ := s["updatedInput"].(map[string]any); in["file_path"] != mirror {
		t.Errorf("Edit of every a: answer %v", s)
	}

	s = part(t, run(t, "pre-tool-use", tool("Write", map[string]any{"file_path": path, "content": "package a\n"})))
	if in, _ := s["updatedInput"].(map[string]any); in["file_path"] != mirror || in["content"] != "package a\n" {
		t.Errorf("Write: updatedInput = %v", in)
	}

	// The copy itself, a file that is not source, and a new file are left alone.
	for _, in := range []map[string]any{
		{"file_path": mirror, "old_string": "return 1", "new_string": "return 2"},
		{"file_path": filepath.Join(root, "notes.txt"), "old_string": "hi", "new_string": "ho"},
	} {
		if answer := run(t, "pre-tool-use", tool("Edit", in)); answer != nil {
			t.Errorf("Edit %v: answer %v", in["file_path"], answer)
		}
	}
	if answer := run(t, "pre-tool-use", tool("Write", map[string]any{"file_path": filepath.Join(root, "new.go"), "content": "package a\n"})); answer != nil {
		t.Errorf("a new file: answer %v", answer)
	}
}

// The event after a redirected Edit may name either file: the edit is in
// the copy, and it reaches the original both ways.
func TestEditReachesTheOriginalWhicheverFileIsNamed(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := copyPath(root, "a.go")
	write(t, mirror, strings.Replace(compact, "return 1", "return 4", 1))
	if answer := run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": filepath.Join(root, "a.go")})); !went(answer, "a.go") {
		t.Errorf("answer = %v", answer)
	}
	if got := read(t, filepath.Join(root, "a.go")); !strings.Contains(got, "return 4 // one") {
		t.Errorf("original = %q", got)
	}
	// And one that cannot be applied is reported both ways.
	write(t, mirror, "package a\nfunc F()int{return 1\n")
	answer := run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": filepath.Join(root, "a.go")}))
	if why, _ := answer["reason"].(string); answer["decision"] != "block" || !strings.Contains(why, "a.go") {
		t.Errorf("answer = %v", answer)
	}
}

// A Write over a source file lands in its copy, laid out as the agent
// wrote it. The merge keeps the comments of the code that did not change.
func TestWriteOverACopyKeepsTheComments(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := copyPath(root, "a.go")
	write(t, mirror, "package a\n\nfunc F() int {\n\treturn 5\n}\n\nfunc G() int { return 6 }\n")
	if answer := run(t, "post-tool-use", tool("Write", map[string]any{"file_path": mirror})); !went(answer, "a.go") {
		t.Errorf("answer = %v", answer)
	}
	got := read(t, filepath.Join(root, "a.go"))
	for _, want := range []string{"// Package a is a test.", "// F returns one.", "return 5 // one", "func G() int { return 6 }"} {
		if !strings.Contains(got, want) {
			t.Errorf("original lacks %q:\n%s", want, got)
		}
	}
}

// A Write that leaves a copy empty, or with no package clause, is no change
// that can be carried over: the file would be emptied, or stop being a Go
// file. The real file stays as it is, the agent is told, and the copy is
// what it was.
func TestACopyThatIsNoFileDoesNotTouchTheRealOne(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := copyPath(root, "a.go")
	before := read(t, mirror)
	for _, written := range []string{"", "func F()int{\nreturn 1}\n"} {
		write(t, mirror, written) // what the Write tool did
		answer := run(t, "post-tool-use", tool("Write", map[string]any{"file_path": mirror}))
		if why, _ := answer["reason"].(string); answer["decision"] != "block" || !strings.Contains(why, "a.go") || !strings.Contains(why, "parse") {
			t.Errorf("copy written as %q: answer = %v", written, answer)
		}
		if got := read(t, filepath.Join(root, "a.go")); got != src {
			t.Errorf("copy written as %q: the real file is now %q", written, got)
		}
		if got := read(t, mirror); got != before {
			t.Errorf("copy written as %q: the copy is now %q", written, got)
		}
	}
}

// An older file is not as today's gofmt leaves it: one comment without a
// space after its slashes is enough. An Edit of its copy reaches the file
// laid out as gofmt lays code out all the same. The line after the edit
// keeps its indentation, and the comment stays as it was written.
func TestAnEditOfAFileGofmtWouldChangeIsLaidOut(t *testing.T) {
	old := "package a\n\n//f(a) doubles.\nfunc f(a int) int {\n\tif a < 0 {\n\t\treturn 0\n\t}\n\treturn 2 * a\n}\n"
	root := repo(t, map[string]string{"a.go": old})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := copyPath(root, "a.go")
	head := "func f(a int)int{\n"
	if copy := read(t, mirror); strings.Count(copy, head) != 1 {
		t.Fatalf("copy = %q", copy)
	}
	write(t, mirror, strings.Replace(read(t, mirror), head, head+"n:=0\nfor i:=0;i<3;i++{\nn+=i}\n_=n\n", 1)) // what the Edit tool did
	if answer := run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": mirror})); !went(answer, "a.go") {
		t.Errorf("answer = %v", answer)
	}
	want := strings.Replace(old, "func f(a int) int {\n", "func f(a int) int {\n\tn := 0\n\tfor i := 0; i < 3; i++ {\n\t\tn += i\n\t}\n\t_ = n\n", 1)
	if got := read(t, filepath.Join(root, "a.go")); got != want {
		t.Errorf("the real file:\n--- got\n%s--- want\n%s", got, want)
	}
}

// The agent goes on from the text it wrote: the copy is not put back in
// compact form under its hands. That waits for the next session.
func TestEditedCopyStaysAsWrittenForTheSession(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := copyPath(root, "a.go")
	edited := "package a\nfunc F() int {\n\tx := 1 // set\n\treturn x\n}\n"
	write(t, mirror, edited) // what the Edit tool did
	if answer := run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": mirror})); !went(answer, "a.go") {
		t.Errorf("answer = %v", answer)
	}
	if got := read(t, filepath.Join(root, "a.go")); !strings.Contains(got, "x := 1 // set") || !strings.Contains(got, "// F returns one.") {
		t.Errorf("original = %q", got)
	}
	// Read, Grep and a second Edit all meet the text as it was written.
	run(t, "pre-tool-use", tool("Read", map[string]any{"file_path": filepath.Join(root, "a.go")}))
	in := tool("Grep", map[string]any{"pattern": "x"})
	in["cwd"] = root
	run(t, "pre-tool-use", in)
	if read(t, mirror) != edited {
		t.Errorf("copy = %q", read(t, mirror))
	}
	run(t, "session-start", map[string]any{"cwd": root})
	if got := read(t, mirror); got != "package a\nfunc F()int{\nx:=1\nreturn x}\n" {
		t.Errorf("copy at the next session = %q", got)
	}
}

// A change that reached the real file is confirmed in a few words. Without
// them seven sessions in eight ran git diff to see whether the change they
// made in a copy was in the file.
func TestAChangeThatWentThroughIsConfirmed(t *testing.T) {
	root := repo(t, map[string]string{"x/a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	path, mirror := filepath.Join(root, "x/a.go"), copyPath(root, "x/a.go")
	for i, named := range []string{mirror, path} {
		write(t, mirror, strings.Replace(read(t, mirror), "return", fmt.Sprintf("_=%d\nreturn", i), 1))
		s := part(t, run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": named})))
		if note, _ := s["additionalContext"].(string); note != "laconic: x/a.go is updated." || !strings.Contains(read(t, path), fmt.Sprintf("_ = %d", i)) {
			t.Errorf("Edit of %s: note %q, file %q", named, note, read(t, path))
		}
	}
	// Nothing changed, nothing to confirm.
	if answer := run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": mirror})); answer != nil {
		t.Errorf("an Edit that changed nothing: answer %v", answer)
	}
}

func TestEditOfTheCopyReachesTheOriginal(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := copyPath(root, "a.go")
	write(t, mirror, strings.Replace(compact, "return 1", "return 1+1", 1)) // what the Edit tool did
	// Nothing is said about an edit that went through: the agent is told
	// when one did not.
	if answer := run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": mirror})); !went(answer, "a.go") {
		t.Errorf("answer = %v", answer)
	}
	if want := strings.Replace(src, "return 1 // one", "return 1 + 1 // one", 1); read(t, filepath.Join(root, "a.go")) != want {
		t.Errorf("original = %q", read(t, filepath.Join(root, "a.go")))
	}
}

func TestEditThatDoesNotParseIsReported(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := copyPath(root, "a.go")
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
	mirror := copyPath(root, "a.go")
	changed := strings.Replace(src, "return 1", "return 7", 1)
	write(t, filepath.Join(root, "a.go"), changed)
	write(t, mirror, "package a\nfunc F()int{return 2}\n")
	answer := run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": mirror}))
	why, _ := answer["reason"].(string)
	if answer["decision"] != "block" || !strings.Contains(why, "original changed") || !strings.Contains(why, "Read") || strings.Contains(why, "parse") {
		t.Errorf("answer = %v", answer)
	}
	if read(t, filepath.Join(root, "a.go")) != changed || read(t, mirror) != "package a\nfunc F()int{\nreturn 7}\n" {
		t.Errorf("original %q, copy %q", read(t, filepath.Join(root, "a.go")), read(t, mirror))
	}
}

func TestNewFileWrittenAsACopyBecomesAnOriginal(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := copyPath(root, "x/b.go")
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
	if got := read(t, copyPath(root, "a.go")); !strings.Contains(got, "return 3") {
		t.Errorf("copy = %q", got)
	}
}

func TestGlobLeavesTheMirrorOut(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	found := map[string]any{"filenames": []any{"a.go", ".laconic/mirror/a.go.lc", "x/.laconic/mirror/b.go.lc"},
		"durationMs": 3.0, "numFiles": 3.0, "truncated": false, "totalMatches": 3.0, "countIsComplete": true}
	in := tool("Glob", map[string]any{"pattern": "**/*.go"})
	in["tool_response"] = found
	out, _ := part(t, run(t, "post-tool-use", in))["updatedToolOutput"].(map[string]any)
	if names, _ := out["filenames"].([]any); len(names) != 1 || names[0] != "a.go" || out["numFiles"] != 1.0 || out["totalMatches"] != 1.0 || out["durationMs"] != 3.0 {
		t.Errorf("updatedToolOutput = %v", out)
	}
	// Asked for by name, the mirror is shown.
	in = tool("Glob", map[string]any{"pattern": ".laconic/mirror/**/*.lc"})
	in["tool_response"] = found
	if answer := run(t, "post-tool-use", in); answer != nil {
		t.Errorf("answer = %v", answer)
	}
}

// A search of source files is a search of their copies: what Grep shows is
// compact text, and its line numbers are the ones Read goes by.
func TestGrepSearchesTheCopies(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src, "x/b.go": src, "notes.txt": "func F is here\n", "docs/readme.md": "nothing\n"})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := filepath.Join(root, ".laconic/mirror")
	for _, c := range []struct {
		name string
		in   map[string]any
		path string
		glob any // the filter by name the search goes on with
	}{
		{"a source file", map[string]any{"pattern": "F", "path": filepath.Join(root, "a.go")}, copyPath(root, "a.go"), nil},
		{"a relative path", map[string]any{"pattern": "F", "path": "x/b.go"}, copyPath(root, "x/b.go"), nil},
		{"a folder, by glob", map[string]any{"pattern": "F", "path": root, "glob": "*.go"}, mirror, "*.go *.go.lc"},
		{"the working folder, by type", map[string]any{"pattern": "F", "type": "go", "output_mode": "content"}, mirror, nil},
		{"a subfolder", map[string]any{"pattern": "F", "path": filepath.Join(root, "x")}, filepath.Join(mirror, "x"), nil},
		{"a glob of two kinds", map[string]any{"pattern": "return 1", "glob": "*.{go,md}"}, mirror, "*.{go,md} *.{go,md}.lc"},
		{"a type and a glob", map[string]any{"pattern": "F", "type": "go", "glob": "x/** !*_test.go"}, mirror, "**/x/** **/x/**.lc !*_test.go !*_test.go.lc"},
		{"a glob with a folder in it", map[string]any{"pattern": "F", "glob": "x/*.go,/x/b.go"}, mirror, "**/x/*.go **/x/*.go.lc **/x/b.go **/x/b.go.lc"},
		{"a glob at any depth, and one left out", map[string]any{"pattern": "F", "glob": "**/b.go !x/a.go"}, mirror, "**/b.go **/b.go.lc !**/x/a.go !**/x/a.go.lc"},
	} {
		in := tool("Grep", c.in)
		in["cwd"] = root
		s := part(t, run(t, "pre-tool-use", in))
		got, _ := s["updatedInput"].(map[string]any)
		// A copy has its own ending, so a search that goes by name must
		// ask for it: each pattern is there a second time with that
		// ending. A pattern that names a folder is told from where the
		// search tool was started, not from the folder searched: in the
		// mirror it holds at any depth. A type cannot be told of the
		// ending; the mirror holds source files only, and it is left out.
		pattern := c.in["pattern"]
		if pattern == "return 1" {
			pattern = "return ?1" // a copy may have no space where the file has one
		}
		if _, typed := got["type"]; got["path"] != c.path || got["pattern"] != pattern || got["glob"] != c.glob || typed || got["output_mode"] != c.in["output_mode"] {
			t.Errorf("%s: updatedInput = %v", c.name, got)
		}
		if note, has := s["additionalContext"]; has {
			t.Errorf("%s: note %v", c.name, note)
		}
	}

	// A search of every file covers the copies; the agent is told which
	// other files hold a match, so that nothing is missed.
	in := tool("Grep", map[string]any{"pattern": "func F", "-i": true})
	in["cwd"] = root
	s := part(t, run(t, "pre-tool-use", in))
	if got, _ := s["updatedInput"].(map[string]any); got["path"] != mirror {
		t.Errorf("every file: updatedInput = %v", got)
	}
	if note, _ := s["additionalContext"].(string); !strings.Contains(note, "notes.txt") || strings.Contains(note, "readme.md") {
		t.Errorf("every file: note %q", note)
	}

	// Searches that cannot reach a source file are left alone.
	for name, c := range map[string]map[string]any{
		"another kind by glob":      {"pattern": "F", "glob": "*.md"},
		"another kind by type":      {"pattern": "F", "type": "md"},
		"a file that is not source": {"pattern": "F", "path": filepath.Join(root, "notes.txt")},
		"a folder without source":   {"pattern": "F", "path": filepath.Join(root, "docs")},
		"the copies themselves":     {"pattern": "F", "path": mirror},
		"outside the repository":    {"pattern": "F", "path": "/etc"},
	} {
		in := tool("Grep", c)
		in["cwd"] = root
		if answer := run(t, "pre-tool-use", in); answer != nil {
			t.Errorf("%s: answer %v", name, answer)
		}
	}
}

// An agent writes a pattern for the code as gofmt lays it out. A copy has
// none of those spaces, and the pattern found nothing there: the agent read
// the file to find the function. The search of the copies runs with a
// pattern in which a space may be absent.
func TestGrepPatternAllowsForTheCompactForm(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src, "x/b.go": src, "notes.txt": "func F() int\n"})
	run(t, "session-start", map[string]any{"cwd": root})
	for name, more := range map[string]map[string]any{
		"a file":   {"path": filepath.Join(root, "a.go")},
		"a folder": {"glob": "*.go"},
		"all":      {},
	} {
		in := map[string]any{"pattern": `func F\(\) int`, "output_mode": "content"}
		for k, v := range more {
			in[k] = v
		}
		ev := tool("Grep", in)
		ev["cwd"] = root
		s := part(t, run(t, "pre-tool-use", ev))
		got, _ := s["updatedInput"].(map[string]any)
		if got["pattern"] != `func ?F\(\) ?int` {
			t.Errorf("%s: the search goes on with %q", name, got["pattern"])
		}
		// The files that are not copies are looked through with the
		// pattern as it was written.
		if note, _ := s["additionalContext"].(string); name == "all" && !strings.Contains(note, "notes.txt") {
			t.Errorf("%s: note %q", name, note)
		}
	}
}

// What a search of the copies found is shown under the files' own names.
func TestGrepResultsNameTheFilesThemselves(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src, "x/b.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	mirror := filepath.Join(root, ".laconic/mirror")
	in := tool("Grep", map[string]any{"pattern": "F", "path": mirror})
	in["cwd"] = root
	in["tool_response"] = map[string]any{"mode": "content", "numFiles": 0.0, "filenames": []any{},
		"content": ".laconic/mirror/a.go.lc:2:func F()int{\n.laconic/mirror/a.go.lc-3-return 1}\n.laconic/mirror/x/b.go.lc:2:[Omitted long matching line]\n.laconic/mirror/x.lc/c.go.lc:7:x:=\".lc:\"", "numLines": 4.0}
	out, _ := part(t, run(t, "post-tool-use", in))["updatedToolOutput"].(map[string]any)
	// A file is named once, on a line of its own, and its lines follow
	// with their numbers: the path in front of every line was a fifth of
	// what a search returned. A match that begins a declaration says
	// where the declaration ends.
	if out["content"] != "a.go\n2..3:func F()int{\n3-return 1}\nx/b.go\n2..3:[Omitted long matching line]\nx.lc/c.go\n7:x:=\".lc:\"" || out["numLines"] != 4.0 {
		t.Errorf("content: updatedToolOutput = %v", out)
	}
	in["tool_response"] = map[string]any{"mode": "files_with_matches", "numFiles": 2.0,
		"filenames": []any{".laconic/mirror/a.go.lc", copyPath(root, "x/b.go")}}
	out, _ = part(t, run(t, "post-tool-use", in))["updatedToolOutput"].(map[string]any)
	if names, _ := out["filenames"].([]any); len(names) != 2 || names[0] != "a.go" || names[1] != filepath.Join(root, "x/b.go") {
		t.Errorf("files: updatedToolOutput = %v", out)
	}
	// A search elsewhere is not touched.
	in = tool("Grep", map[string]any{"pattern": "F", "path": filepath.Join(root, "docs")})
	in["cwd"] = root
	in["tool_response"] = map[string]any{"mode": "content", "content": "docs/x.md:1:F"}
	if answer := run(t, "post-tool-use", in); answer != nil {
		t.Errorf("answer = %v", answer)
	}
}

const two = "package a\n\n// F is long.\nfunc F() int {\n\tx := 1\n\treturn x\n}\n\nfunc G() int {\n\treturn 2\n}\n"

// An agent that sees where a function ends reads that function. One that
// does not asks for a guess at it, 200 lines or 400, or for 40 lines after
// the match. So a match on the first line of a declaration is numbered
// first..last, and lines asked for after it stop where it ends.
func TestGrepResultsSayWhereADeclarationEnds(t *testing.T) {
	root := repo(t, map[string]string{"a.go": two})
	run(t, "session-start", map[string]any{"cwd": root})
	if got, want := read(t, copyPath(root, "a.go")), "package a\nfunc F()int{\nx:=1\nreturn x}\nfunc G()int{\nreturn 2}\n"; got != want {
		t.Fatalf("the copy is %q", got)
	}
	mirror := filepath.Join(root, ".laconic/mirror")
	const at = ".laconic/mirror/a.go.lc"
	for _, c := range []struct {
		name    string
		in      map[string]any
		content string
		want    string // "" for an answer that leaves the result as it is
	}{
		{"lines after a declaration", map[string]any{"path": mirror, "-A": 4.0},
			at + ":2:func F()int{\n" + at + "-3-x:=1\n" + at + "-4-return x}\n" + at + "-5-func G()int{\n" + at + "-6-return 2}",
			"a.go\n2..4:func F()int{\n3-x:=1\n4-return x}"},
		{"lines around it are all kept", map[string]any{"path": mirror, "-C": 1.0},
			at + "-1-package a\n" + at + ":2:func F()int{\n" + at + "-3-x:=1",
			"a.go\n1-package a\n2..4:func F()int{\n3-x:=1"},
		{"lines before and after", map[string]any{"path": mirror, "-A": 4.0, "-B": 1.0},
			at + "-1-package a\n" + at + ":2:func F()int{\n" + at + "-3-x:=1\n" + at + "-4-return x}\n" + at + "-5-func G()int{\n" + at + "-6-return 2}",
			"a.go\n1-package a\n2..4:func F()int{\n3-x:=1\n4-return x}\n5-func G()int{\n6-return 2}"},
		{"a match inside a function", map[string]any{"path": mirror, "-A": 2.0},
			at + ":3:x:=1\n" + at + "-4-return x}\n" + at + "-5-func G()int{",
			"a.go\n3:x:=1\n4-return x}\n5-func G()int{"},
		{"two declarations", map[string]any{"path": mirror, "-A": 3.0},
			at + ":2:func F()int{\n" + at + "-3-x:=1\n" + at + "-4-return x}\n" + at + ":5:func G()int{\n" + at + "-6-return 2}",
			"a.go\n2..4:func F()int{\n3-x:=1\n4-return x}\n5..6:func G()int{\n6-return 2}"},
		{"groups apart", map[string]any{"path": mirror, "-A": 1.0},
			at + ":2:func F()int{\n" + at + "-3-x:=1\n--\n" + at + ":5:func G()int{\n" + at + "-6-return 2}",
			"a.go\n2..4:func F()int{\n3-x:=1\n--\n5..6:func G()int{\n6-return 2}"},
		// A search of one file names no file on its lines.
		{"one file", map[string]any{"path": copyPath(root, "a.go"), "-A": 9.0},
			"2:func F()int{\n3-x:=1\n4-return x}\n5-func G()int{\n6-return 2}",
			"2..4:func F()int{\n3-x:=1\n4-return x}"},
		{"one file, nothing to add", map[string]any{"path": copyPath(root, "a.go")}, "3:x:=1", ""},
		{"one file, and a line that is not of it", map[string]any{"path": copyPath(root, "a.go")},
			"2:func F()int{\nx: no number\n--\n[Showing results with pagination = limit: 2]",
			"2..4:func F()int{\nx: no number\n--\n[Showing results with pagination = limit: 2]"},
		{"a line that names no copy", map[string]any{"path": mirror},
			at + ":3:x:=1\n.laconic/mirror/notes:1:x\n" + at + ":5:func G()int{",
			"a.go\n3:x:=1\nnotes:1:x\na.go\n5..6:func G()int{"},
	} {
		c.in["pattern"], c.in["output_mode"] = "x", "content"
		in := tool("Grep", c.in)
		in["cwd"] = root
		in["tool_response"] = map[string]any{"mode": "content", "numFiles": 0.0, "filenames": []any{}, "content": c.content, "numLines": 5.0}
		answer := run(t, "post-tool-use", in)
		if c.want == "" {
			if answer != nil {
				t.Errorf("%s: answer %v", c.name, answer)
			}
			continue
		}
		if out, _ := part(t, answer)["updatedToolOutput"].(map[string]any); out["content"] != c.want {
			t.Errorf("%s: content\n%s\nwant\n%s", c.name, out["content"], c.want)
		}
	}
	// A count is a number for each file, not lines of it.
	in := tool("Grep", map[string]any{"pattern": "x", "path": mirror, "output_mode": "count"})
	in["cwd"] = root
	in["tool_response"] = map[string]any{"mode": "count", "content": at + ":2", "numMatches": 2.0}
	if out, _ := part(t, run(t, "post-tool-use", in))["updatedToolOutput"].(map[string]any); out["content"] != "a.go:2" {
		t.Errorf("a count: %v", out)
	}
}

// The shell is not a way round: a command that would print a source file
// as it is on disk, or write one, is refused. Commands that build, test,
// format or list are not the agent reading or writing, and go through.
func TestShellCommandsOnSourceFiles(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src, "x/b.go": src, "notes.txt": "hi\n"})
	run(t, "session-start", map[string]any{"cwd": root})
	bash := func(command string) map[string]any {
		in := tool("Bash", map[string]any{"command": command})
		in["cwd"] = root
		return run(t, "pre-tool-use", in)
	}
	for _, command := range []string{
		"cat a.go",
		"cat ./a.go notes.txt",
		"cat " + filepath.Join(root, "a.go"),
		"cat *.go",
		"head -n 20 a.go",
		"tail -5 x/b.go",
		"nl -ba a.go | sed -n '1,3p'",
		"sed -n '1,5p' a.go",
		"sed -i 's/1/2/' a.go",
		"awk '{print}' a.go",
		"FOO=1 cat a.go",
		"cd x && cat b.go",
		"go test ./... && cat a.go",
		"cat a.go | head -3",
		"echo \"$(cat a.go)\"",
		"grep -n F a.go",
		"grep -rn F .",
		"grep -rn F",
		"grep -rn --include='*.go' F .",
		"rg F",
		"rg -n F x",
		"echo hi > a.go",
		"echo hi >> x/b.go",
		"printf x | tee a.go",
		"git diff",
		"git diff a.go",
		"git diff HEAD~1 -- x",
		"git --no-pager diff",
		"git show",
		"git show HEAD:a.go",
		"git cat-file -p :a.go",
		"git log -p",
		"git blame a.go",
		"git grep F",
		"gofmt -d a.go",
		"gofmt a.go",
		"cat < a.go",
		"diff <(cat a.go) notes.txt",
	} {
		answer := bash(command)
		if answer == nil {
			t.Errorf("%q went through", command)
			continue
		}
		s := part(t, answer)
		if why, _ := s["permissionDecisionReason"].(string); s["permissionDecision"] != "deny" || !strings.Contains(why, "Read") {
			t.Errorf("%q: answer %v", command, s)
		}
	}
	for _, command := range []string{
		"go test ./...",
		"go vet ./... && gofmt -l .",
		"gofmt -w a.go",
		"gofmt -l -d notes.txt",
		"go test ./... 2>&1 | grep -n FAIL",
		"go test ./... | rg -n FAIL",
		"grep -rln F .",
		"go run ./cmd | head",
		"git status --short",
		"git diff --stat",
		"git diff --name-only HEAD~1",
		"git diff -- notes.txt",
		"git show --stat",
		"git log --oneline -3",
		"git add a.go && git commit -m 'cat a.go'",
		"cat notes.txt",
		"head -3 notes.txt && go build ./...",
		"grep -c hi notes.txt",
		"grep -rn hi --include='*.txt' .",
		"rg hi -g '*.txt'",
		"wc -l a.go",
		"ls -la",
		"find . -name '*.go'",
		"cat .laconic/mirror/a.go.lc",
		"cat missing.go",
		"echo 'cat a.go'",
		"echo hi > new.go",
		"cat > new.go <<'EOF'\npackage a\n\nfunc cat() { head(a.go) }\nEOF",
		"rm x/b.go",
	} {
		if answer := bash(command); answer != nil {
			t.Errorf("%q: answer %v", command, answer)
		}
	}
}

// A command that walks the tree for Go files finds the copies too; they
// are taken out of what it printed.
func TestShellOutputLeavesTheMirrorOut(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	response := map[string]any{"stdout": ".laconic/mirror/a.go.lc\na.go\n./.laconic/mirror/x/b.go.lc", "stderr": "", "interrupted": false, "isImage": false, "noOutputExpected": false}
	in := tool("Bash", map[string]any{"command": "gofmt -l . && go vet ./..."})
	in["tool_response"] = response
	out, _ := part(t, run(t, "post-tool-use", in))["updatedToolOutput"].(map[string]any)
	if out["stdout"] != "a.go" || out["stderr"] != "" || out["interrupted"] != false {
		t.Errorf("updatedToolOutput = %v", out)
	}
	// Asked for by name, the mirror is shown; and other output is not touched.
	in = tool("Bash", map[string]any{"command": "ls .laconic/mirror"})
	in["tool_response"] = response
	if answer := run(t, "post-tool-use", in); answer != nil {
		t.Errorf("answer = %v", answer)
	}
	in = tool("Bash", map[string]any{"command": "go test ./..."})
	in["tool_response"] = map[string]any{"stdout": "ok  \ta\t0.1s", "stderr": ""}
	if answer := run(t, "post-tool-use", in); answer != nil {
		t.Errorf("answer = %v", answer)
	}
}

// A new file is written at its own path, and the agent knows it as it
// wrote it. The next Edit, with that text, must go through.
func TestNewFileIsEditedAsWritten(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	text := "package a\n\n// G is new.\nfunc G() int {\n\treturn 7 // seven\n}\n"
	path, mirror := filepath.Join(root, "b.go"), copyPath(root, "b.go")
	in := map[string]any{"file_path": path, "content": text}
	if answer := run(t, "pre-tool-use", tool("Write", in)); answer != nil {
		t.Fatalf("Write of a new file: %v", answer)
	}
	write(t, path, text)
	if answer := run(t, "post-tool-use", tool("Write", in)); answer != nil {
		t.Errorf("after the Write: %v", answer)
	}
	if got := read(t, mirror); got != text {
		t.Errorf("copy = %q", got)
	}

	edit := map[string]any{"file_path": path, "old_string": "\treturn 7 // seven", "new_string": "\treturn 8 // eight"}
	h := part(t, run(t, "pre-tool-use", tool("Edit", edit)))
	if got, _ := h["updatedInput"].(map[string]any); got["file_path"] != mirror || h["permissionDecision"] != nil {
		t.Fatalf("Edit = %v", h)
	}
	write(t, mirror, strings.Replace(text, "return 7 // seven", "return 8 // eight", 1))
	edit["file_path"] = mirror
	if answer := run(t, "post-tool-use", tool("Edit", edit)); !went(answer, "b.go") {
		t.Errorf("after the Edit: %v", answer)
	}
	if got := read(t, path); got != strings.Replace(text, "return 7 // seven", "return 8 // eight", 1) {
		t.Errorf("original = %q", got)
	}

	// The same for a file written at the copy's path.
	mirror = copyPath(root, "c.go")
	typed := "package a\n// H is new.\nfunc H() int { return 8 }\n"
	write(t, mirror, typed)
	h = part(t, run(t, "post-tool-use", tool("Write", map[string]any{"file_path": mirror, "content": typed})))
	if note, _ := h["additionalContext"].(string); !strings.Contains(note, "created c.go") {
		t.Errorf("note = %q", note)
	}
	if got := read(t, mirror); got != typed {
		t.Errorf("copy = %q", got)
	}
	if got := read(t, filepath.Join(root, "c.go")); !strings.Contains(got, "\n\n// H is new.\nfunc H() int { return 8 }\n") {
		t.Errorf("original = %q", got)
	}
}

// A hook that breaks must come back as an error, which the command turns
// into exit status 1: Claude Code carries on after that. A panic would
// exit with 2, which blocks the tool call and shows the agent a stack.
func TestAHookThatPanicsIsAnError(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	events["boom"] = func(string, event) (any, error) { panic("out of range") }
	defer delete(events, "boom")
	in, _ := json.Marshal(map[string]any{"cwd": root})
	var out bytes.Buffer
	err := Run("boom", bytes.NewReader(in), &out)
	if err == nil || !strings.Contains(err.Error(), "out of range") || out.Len() != 0 {
		t.Errorf("Run = %v, output %q", err, out.String())
	}
}

// An agent that makes up the copy's path from the file's own leaves the
// ending out. A Read or a Write so named is sent to the copy; nothing is
// written into the mirror under a name no sync would look for.
func TestACopyNamedWithoutItsEndingIsFound(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	bare := filepath.Join(root, ".laconic/mirror")
	s := part(t, run(t, "pre-tool-use", tool("Read", map[string]any{"file_path": filepath.Join(bare, "a.go"), "limit": 5.0})))
	if in, _ := s["updatedInput"].(map[string]any); in["file_path"] != copyPath(root, "a.go") || in["limit"] != 5.0 {
		t.Errorf("Read: updatedInput = %v", in)
	}
	s = part(t, run(t, "pre-tool-use", tool("Write", map[string]any{"file_path": filepath.Join(bare, "x/new.go"), "content": "package x\n"})))
	if in, _ := s["updatedInput"].(map[string]any); in["file_path"] != copyPath(root, "x/new.go") || in["content"] != "package x\n" {
		t.Errorf("Write: updatedInput = %v", in)
	}
	// The event after it may name either path: the new file becomes an original.
	write(t, copyPath(root, "x/new.go"), "package x\n")
	s = part(t, run(t, "post-tool-use", tool("Write", map[string]any{"file_path": filepath.Join(bare, "x/new.go")})))
	if note, _ := s["additionalContext"].(string); !strings.Contains(note, "created x/new.go") || read(t, filepath.Join(root, "x/new.go")) != "package x\n" {
		t.Errorf("answer = %v", s)
	}
	// A file that is not source, or that has no copy to read, is left alone.
	for _, in := range []map[string]any{
		tool("Read", map[string]any{"file_path": filepath.Join(bare, "missing.go")}),
		tool("Write", map[string]any{"file_path": filepath.Join(bare, "notes.txt"), "content": "hi"}),
		tool("Read", map[string]any{"file_path": copyPath(root, "a.go")}),
	} {
		if answer := run(t, "pre-tool-use", in); answer != nil {
			t.Errorf("%v: answer %v", in["tool_input"], answer)
		}
	}
}

// A conversation that goes on still holds the text of the copies it edited.
// Claude Code starts the session again when a conversation is resumed or
// forked, and after a compaction, and says which in "source". Only a new
// conversation gets the copies back in compact form: put back under a
// resumed one, a copy no longer held the text the agent had written, and
// its next Edit failed.
func TestCopiesStayAsWrittenWhileAConversationGoesOn(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	start := func(source string) map[string]any {
		t.Helper()
		in := map[string]any{"cwd": root}
		if source != "" {
			in["source"] = source
		}
		return run(t, "session-start", in)
	}
	start("startup")
	mirror := copyPath(root, "a.go")
	edited := "package a\nfunc F() int {\n\tx := 1 // set\n\treturn x\n}\n"
	edit := func() {
		t.Helper()
		write(t, mirror, edited) // what the Edit tool did
		// It is a word that the file has the change, or nothing where
		// the copy held this text already.
		if answer := run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": mirror})); answer != nil && !went(answer, "a.go") {
			t.Fatalf("answer = %v", answer)
		}
	}
	edit()
	for _, source := range []string{"resume", "compact", "fork"} {
		s := part(t, start(source))
		if got := read(t, mirror); got != edited {
			t.Errorf("after %s the copy = %q", source, got)
		}
		// The agent is told again how files are served: after a
		// compaction the first telling is gone.
		if note, _ := s["additionalContext"].(string); !strings.Contains(note, "compact") {
			t.Errorf("after %s: answer %v", source, s)
		}
	}
	for _, source := range []string{"clear", "startup", ""} {
		edit()
		start(source)
		if got := read(t, mirror); got != "package a\nfunc F()int{\nx:=1\nreturn x}\n" {
			t.Errorf("after %q the copy = %q", source, got)
		}
	}
	if got := read(t, filepath.Join(root, "a.go")); !strings.Contains(got, "x := 1 // set") || !strings.Contains(got, "// F returns one.") {
		t.Errorf("original = %q", got)
	}
}

// Another tool changed the original after the agent read the copy: a
// formatter, a code generator, the user's own editor. An Edit that names the
// copy, as an agent is told to, is made on a copy that is up to date, and
// the merge after it has one side. Without that the merge found both sides
// changed, dropped the edit and had the agent read the file again.
func TestEditOfTheCopySyncsFirst(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	run(t, "session-start", map[string]any{"cwd": root})
	path, mirror := filepath.Join(root, "a.go"), copyPath(root, "a.go")
	added := src + "\n// G is new.\nfunc G() int {\n\treturn 2\n}\n"
	write(t, path, added)
	edit := map[string]any{"file_path": mirror, "old_string": "return 1", "new_string": "return 3"}
	if answer := run(t, "pre-tool-use", tool("Edit", edit)); answer != nil {
		t.Errorf("answer = %v", answer) // the call goes on as it is
	}
	if got := read(t, mirror); !strings.Contains(got, "func G()int{") || !strings.Contains(got, "return 1") {
		t.Fatalf("the copy was not brought up to date: %q", got)
	}
	write(t, mirror, strings.Replace(read(t, mirror), "return 1", "return 3", 1)) // what the Edit tool does
	if answer := run(t, "post-tool-use", tool("Edit", edit)); !went(answer, "a.go") {
		t.Errorf("after the Edit: %v", answer)
	}
	if got := read(t, path); got != strings.Replace(added, "return 1 // one", "return 3 // one", 1) {
		t.Errorf("original = %q", got)
	}

	// A Write puts a whole file in place of the copy, from what the agent
	// knew of it. Brought up to date first, the copy would lose to it what
	// the other tool did. So it is not: the merge finds both sides changed
	// and says so.
	changed := strings.Replace(read(t, path), "return 2", "return 4", 1)
	write(t, path, changed)
	stale := read(t, mirror)
	whole := map[string]any{"file_path": mirror, "content": "package a\nfunc F()int{\nreturn 5}\n"}
	if answer := run(t, "pre-tool-use", tool("Write", whole)); answer != nil || read(t, mirror) != stale {
		t.Errorf("Write: answer %v, copy %q", answer, read(t, mirror))
	}
	write(t, mirror, "package a\nfunc F()int{\nreturn 5}\n")
	answer := run(t, "post-tool-use", tool("Write", whole))
	if why, _ := answer["reason"].(string); answer["decision"] != "block" || !strings.Contains(why, "original changed") || read(t, path) != changed {
		t.Errorf("after the Write: %v, original %q", answer, read(t, path))
	}
}

// Where the copy of a file is, and that it is read by now, is said once to
// each agent of a conversation. Said on every Read, it cost some 60 tokens
// each time, on a Read of a few lines too.
func TestTheCopyIsNamedOncePerConversation(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src, "b.go": src})
	start := func(session, source string) {
		t.Helper()
		run(t, "session-start", map[string]any{"cwd": root, "session_id": session, "source": source})
	}
	// note reads a file and returns the note that came with the answer.
	note := func(session, agent, rel string, more map[string]any) string {
		t.Helper()
		in := map[string]any{"file_path": filepath.Join(root, rel)}
		for k, v := range more {
			in[k] = v
		}
		ev := tool("Read", in)
		if session != "" {
			ev["session_id"] = session
		}
		if agent != "" {
			ev["agent_id"] = agent
		}
		s := part(t, run(t, "pre-tool-use", ev))
		if got, _ := s["updatedInput"].(map[string]any); got["file_path"] != copyPath(root, rel) {
			t.Fatalf("Read %s: updatedInput = %v", rel, got)
		}
		text, _ := s["additionalContext"].(string)
		return text
	}
	start("s1", "startup")
	if got := note("s1", "", "a.go", map[string]any{"limit": 5.0}); !strings.Contains(got, copyPath(root, "a.go")) {
		t.Errorf("the first Read: note %q", got)
	}
	for _, more := range []map[string]any{nil, {"offset": 2.0, "limit": 1.0}} {
		if got := note("s1", "", "a.go", more); got != "" {
			t.Errorf("a later Read %v: note %q", more, got)
		}
	}
	// Another file, another conversation, and a subagent, which has a
	// context of its own, have not been told.
	for name, got := range map[string]string{
		"another file":         note("s1", "", "b.go", nil),
		"another conversation": note("s2", "", "a.go", nil),
		"a subagent":           note("s1", "agent-7", "a.go", nil),
	} {
		if got == "" {
			t.Errorf("%s: no note", name)
		}
	}
	if got := note("s1", "agent-7", "a.go", nil); got != "" {
		t.Errorf("the subagent's second Read: note %q", got)
	}
	// A conversation that is resumed still has the note. After a
	// compaction it may not, and a new one never had it.
	start("s1", "resume")
	if got := note("s1", "", "a.go", nil); got != "" {
		t.Errorf("after a resume: note %q", got)
	}
	for _, source := range []string{"compact", "clear", "startup"} {
		start("s1", source)
		if got := note("s1", "", "a.go", nil); got == "" {
			t.Errorf("after %s: no note", source)
		}
		if got := note("s1", "agent-7", "a.go", nil); got == "" {
			t.Errorf("after %s, the subagent: no note", source)
		}
	}
	if got := note("s2", "", "a.go", nil); got != "" {
		t.Errorf("the other conversation was made to forget: note %q", got)
	}
	// An event that does not say which conversation it is from: told each time.
	for i := 0; i < 2; i++ {
		if got := note("", "", "a.go", nil); got == "" {
			t.Error("no session: no note")
		}
	}
	// A session id is not trusted as a file name.
	if got := note("../../x", "", "a.go", nil); got == "" || exists(filepath.Join(root, "x")) || exists(filepath.Join(root, ".laconic", "x")) {
		t.Errorf("an odd session id: note %q", got)
	}
}
