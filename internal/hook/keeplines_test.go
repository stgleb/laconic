package hook

import (
	"path/filepath"
	"strings"
	"testing"
)

// keptLines is the copy of src that keeps the source's lines: the file
// without its comments and blank lines.
const keptLines = "package a\nfunc F() int {\n\treturn 1\n}\n"

// A window of 200 lines of a compact copy holds twice the code that 200
// lines of the file hold, and in the sessions that were measured an agent
// asked for its windows in lines all the same. Copies can be asked to keep
// the source's lines, by laconic.json or by the environment.
func TestCopiesKeepTheSourcesLinesWhenAskedTo(t *testing.T) {
	for _, how := range []string{"laconic.json", "the environment"} {
		files := map[string]string{"a.go": src}
		env := "1"
		if how == "laconic.json" {
			files["laconic.json"], env = `{"plugins":["go"],"keepLines":true}`, ""
		}
		root := repo(t, files)
		t.Setenv("LACONIC_KEEP_LINES", env)
		s := part(t, run(t, "session-start", map[string]any{"cwd": root}))
		if got := read(t, copyPath(root, "a.go")); got != keptLines {
			t.Errorf("by %s: mirror copy = %q", how, got)
		}
		// The note says what such a copy looks like.
		note, _ := s["additionalContext"].(string)
		if !strings.Contains(note, "without their comments and blank lines") || strings.Contains(note, "one statement to a line") || strings.Contains(note, "indentation") {
			t.Errorf("by %s: the note does not describe the copies as they are: %q", how, note)
		}
		for _, part := range []string{"outline", "first..last", "offset and limit", copyPath(root, "<same relative path>"), "new file at its normal path"} {
			if !strings.Contains(note, part) {
				t.Errorf("by %s: the note does not say %q: %q", how, part, note)
			}
		}
		// An edit of such a copy reaches the file, which keeps its comments.
		mirror := copyPath(root, "a.go")
		write(t, mirror, strings.Replace(keptLines, "\treturn 1\n", "\tx := 2\n\treturn x\n", 1))
		if answer := run(t, "post-tool-use", tool("Edit", map[string]any{"file_path": mirror})); !went(answer, "a.go") {
			t.Errorf("by %s: answer = %v", how, answer)
		}
		if want := strings.Replace(src, "\treturn 1 // one\n", "\tx := 2\n\treturn x // one\n", 1); read(t, filepath.Join(root, "a.go")) != want {
			t.Errorf("by %s: original = %q", how, read(t, filepath.Join(root, "a.go")))
		}
	}
}

// A file is long when it holds much, not when its copy has many lines: a
// copy that keeps the source's lines has half as much on a line again.
func TestALongFileThatKeepsItsLinesOpensAsAnOutline(t *testing.T) {
	root := repo(t, map[string]string{"x/long.go": long(), "x/short.go": strings.Join(strings.SplitAfter(long(), "\n")[:15*30+2], "")})
	t.Setenv("LACONIC_KEEP_LINES", "1")
	run(t, "session-start", map[string]any{"cwd": root, "session_id": "s"})
	for name, lines := range map[string]int{"x/long.go": 521, "x/short.go": 391} {
		if n := strings.Count(read(t, copyPath(root, name)), "\n"); n != lines {
			t.Fatalf("the copy of %s has %d lines, want %d", name, n, lines)
		}
	}
	sent := func(name string) string {
		ev := tool("Read", map[string]any{"file_path": filepath.Join(root, name)})
		ev["session_id"], ev["cwd"] = "s", root
		got, _ := part(t, run(t, "pre-tool-use", ev))["updatedInput"].(map[string]any)
		file, _ := got["file_path"].(string)
		return file
	}
	if file := sent("x/long.go"); file != filepath.Join(root, ".laconic/outline/x/long.go.txt") {
		t.Errorf("a copy of 521 lines was sent to %s", file)
	} else if lines := strings.Split(read(t, file), "\n"); lines[1] != "2..14: func F0(n int) int" {
		t.Errorf("the outline begins %q", lines[:2])
	}
	// A copy of 391 such lines is not long: it is, from 450 lines on.
	if file := sent("x/short.go"); file != copyPath(root, "x/short.go") {
		t.Errorf("a copy of 391 lines was sent to %s", file)
	}
}
