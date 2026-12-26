package hook

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// A compiler, a test and a stack trace name a place by the line of the real
// file. The agent has the copy, where that line is another one, and had to
// search for the place. The output of a shell command now comes with a note
// that gives the copy's line for each place it names, whether the command
// passed or failed.
func TestShellOutputGetsTheLinesOfTheCopies(t *testing.T) {
	// src: 2 package, 5 func F, 6 return. Its copy: 1, 2, 3.
	root := repo(t, map[string]string{"a.go": src, "x/b.go": src, "y/b.go": src, "x/only_test.go": src, "notes.txt": "hi\n"})
	run(t, "session-start", map[string]any{"cwd": root})
	// note returns what is said about the output of a command that ran in cwd.
	note := func(event, cwd, output string) string {
		t.Helper()
		in := tool("Bash", map[string]any{"command": "go test ./..."})
		in["cwd"] = cwd
		kind := "PostToolUse"
		if event == "post-tool-use-failure" {
			kind = "PostToolUseFailure"
			in["error"] = "Exit code 1\n" + output
		} else {
			in["tool_response"] = map[string]any{"stdout": output, "stderr": "", "interrupted": false, "isImage": false}
		}
		answer := run(t, event, in)
		if answer == nil {
			return ""
		}
		s := part(t, answer)
		if s["hookEventName"] != kind {
			t.Errorf("answer to %s = %v", event, s)
		}
		text, _ := s["additionalContext"].(string)
		return text
	}
	for _, event := range []string{"post-tool-use", "post-tool-use-failure"} {
		for _, c := range []struct{ name, cwd, output, want string }{
			{"a compiler", root, "# example.com/a\n./a.go:6:9: undefined: one\n", "a.go:6 is line 3"},
			{"a test, which names its file only", root, "--- FAIL: TestF (0.00s)\n    only_test.go:5: got 2, want 1\nFAIL\n", "x/only_test.go:5 is line 2"},
			{"a stack trace", filepath.Join(root, "x"), "goroutine 1 [running]:\nmain.F(...)\n\t" + filepath.Join(root, "y/b.go") + ":6 +0x1d\n", "y/b.go:6 is line 3"},
			{"the folder the command ran in", filepath.Join(root, "x"), "b.go:5:1: x\n", "x/b.go:5 is line 2"},
			{"a path from the root, wherever the command ran", filepath.Join(root, "x"), "y/b.go:2: x\n", "y/b.go:2 is line 1"},
			{"a line of comment: the code below it", root, "a.go:4: x\n", "a.go:4 is line 2"},
			{"two places, each once", root, "a.go:6:2: x\na.go:6:9: y\nx/b.go:5: z\n", "a.go:6 is line 3, x/b.go:5 is line 2."},
		} {
			if got := note(event, c.cwd, c.output); !strings.HasPrefix(got, "laconic: ") || !strings.Contains(got, c.want) {
				t.Errorf("%s, %s: note %q, want %q in it", event, c.name, got, c.want)
			}
		}
		for name, output := range map[string]string{
			"no place named":                       "ok  \texample.com/a\t0.1s\n",
			"a name two files have":                "b.go:5: x\n",
			"a file that is not source":            "notes.txt:1: hi\n",
			"a file that is not there":             "missing.go:3: x\n",
			"a line the file does not have":        "a.go:99: x\n",
			"a file outside the repository":        "/usr/lib/go/src/fmt/print.go:12 +0x1\n",
			"a clock, an address, a version, a go": "12:30:05 http://localhost:8080 v1.2:3 go:6\n",
		} {
			if got := note(event, root, output); got != "" {
				t.Errorf("%s, %s: note %q", event, name, got)
			}
		}
		// A long log does not make a long note.
		var log strings.Builder
		for i := 0; i < 40; i++ {
			fmt.Fprintf(&log, "a.go:%d: x\nx/b.go:%d: y\n", 1+i%7, 1+i%7)
		}
		if got := note(event, root, log.String()); strings.Count(got, " is line ") != 10 {
			t.Errorf("%s, a long log: note %q", event, got)
		}
	}

	// The copy the note speaks of is the one that is there now: a file the
	// command itself changed is synced before its lines are told.
	write(t, filepath.Join(root, "a.go"), "package a\n\nfunc E() {}\n\n"+strings.TrimPrefix(src, "// Package a is a test.\npackage a\n"))
	if got := note("post-tool-use", root, "a.go:8: x\n"); !strings.Contains(got, "a.go:8 is line 4") {
		t.Errorf("after the file changed: note %q\ncopy:\n%s", got, read(t, copyPath(root, "a.go")))
	}

	// Lines that name the mirror are still taken out of what a command
	// printed, and the note comes with that.
	in := tool("Bash", map[string]any{"command": "gofmt -l . ; go vet ./..."})
	in["cwd"] = root
	in["tool_response"] = map[string]any{"stdout": ".laconic/rejected/a.go.lc\n./x/b.go:6:2: x\n", "stderr": ""}
	s := part(t, run(t, "post-tool-use", in))
	out, _ := s["updatedToolOutput"].(map[string]any)
	if text, _ := s["additionalContext"].(string); out["stdout"] != "./x/b.go:6:2: x\n" || !strings.Contains(text, "x/b.go:6 is line 3") {
		t.Errorf("answer = %v", s)
	}
	// Other tools are not looked at.
	in = tool("Read", map[string]any{"file_path": filepath.Join(root, "notes.txt")})
	in["error"] = "a.go:6: x"
	if answer := run(t, "post-tool-use-failure", in); answer != nil {
		t.Errorf("a Read that failed: answer %v", answer)
	}
}
