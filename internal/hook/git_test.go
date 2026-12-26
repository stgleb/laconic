package hook

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// sh runs a script in dir, after the file that Claude Code runs before
// every shell command of a session, and returns what it printed. The
// settings git is given through the environment are the ones in env alone,
// whatever the machine the test runs on has of them.
func sh(t *testing.T, dir, envFile, script string, env ...string) string {
	t.Helper()
	cmd := exec.Command("sh", "-c", `. "$1"; `+script, "sh", envFile)
	cmd.Dir = dir
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_CONFIG_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return string(out)
}

// withGit starts a session that Claude Code gives a file for environment
// variables, and returns that file and what the agent was told.
func withGit(t *testing.T, root string) (envFile, note string) {
	t.Helper()
	envFile = filepath.Join(t.TempDir(), "env file.sh")
	write(t, envFile, "export FOO=1\n")
	t.Setenv("CLAUDE_ENV_FILE", envFile)
	s := part(t, run(t, "session-start", map[string]any{"cwd": root, "source": "startup"}))
	note, _ = s["additionalContext"].(string)
	return envFile, note
}

// A diff is how an agent looks over what it changed. git diff prints the
// real text, so it was refused, and the agent read whole copies again: over
// 40 commits of chi that cost 3.4 times the diff. git can be given a filter
// that turns a file into text to compare, and the session start sets
// laconic up as that filter, for the shell commands of the session only:
// through the file Claude Code runs before each of them.
func TestGitIsGivenLaconicAsItsFilter(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src, "x/b.go": src, "notes.txt": "hi\n"})
	envFile, note := withGit(t, root)
	// The session starts again, as after a compaction: nothing is added twice.
	for _, source := range []string{"compact", "resume"} {
		run(t, "session-start", map[string]any{"cwd": root, "source": source})
	}
	text := read(t, envFile)
	attrs := filepath.Join(root, ".laconic", "gitattributes")
	if !strings.HasPrefix(text, "export FOO=1\n") || strings.Count(text, "diff.laconic.textconv") != 1 || strings.Count(text, "export GIT_CONFIG_COUNT=") != 1 {
		t.Errorf("the file for the session's environment:\n%s", text)
	}
	if got := read(t, attrs); !strings.Contains(got, "*.go diff=laconic\n") {
		t.Errorf("attributes = %q", got)
	}
	if !exists(gitMarker(root, "")) {
		t.Error("nothing says the filter is on")
	}
	if !strings.Contains(note, "`git diff`") || !strings.Contains(note, "compact") || strings.Contains(note, "--stat") {
		t.Errorf("the agent is told: %q", note)
	}
	// The compact form has no comments, so a diff of it is empty where
	// only a comment changed. An agent that wrote one is told, or it
	// takes its change for lost.
	if !strings.Contains(note, "a change to a comment does not show") {
		t.Errorf("the agent is not told that git leaves comments out: %q", note)
	}
	// What a shell command of the session finds, read back with git itself.
	if got := sh(t, root, envFile, `echo "$FOO $GIT_CONFIG_COUNT"; git config --get diff.laconic.textconv; git config --get core.attributesFile; git check-attr diff -- a.go x/b.go notes.txt`); !strings.HasPrefix(got, "1 2\n'") ||
		!strings.Contains(got, "' textconv\n"+attrs+"\n") || !strings.Contains(got, "a.go: diff: laconic\nx/b.go: diff: laconic\nnotes.txt: diff: unspecified\n") {
		t.Errorf("a shell command finds:\n%s", got)
	}
	// Settings of this kind that were there already stay, in front of ours.
	if got := sh(t, root, envFile, `echo "$GIT_CONFIG_COUNT $GIT_CONFIG_KEY_0 $GIT_CONFIG_KEY_1"; git config --get core.quotepath`,
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.quotepath", "GIT_CONFIG_VALUE_0=off"); got != "3 core.quotepath diff.laconic.textconv\noff\n" {
		t.Errorf("with a setting of the user's:\n%s", got)
	}
}

// With the filter on, the git commands that show files through it are let
// through. The ones that print a file as a commit holds it, or lines of it
// by their numbers, do not go through the filter and stay refused.
func TestGitCommandsThroughTheFilter(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src, "x/b.go": src, "notes.txt": "hi\n"})
	bash := func(command string) map[string]any {
		in := tool("Bash", map[string]any{"command": command})
		in["cwd"] = root
		return run(t, "pre-tool-use", in)
	}
	shown := []string{"git diff", "git diff a.go", "git diff HEAD~1 -- x", "git --no-pager diff", "git diff | head -50",
		"git show", "git show HEAD~2", "git log -p", "git log -p -3 -- a.go", "git blame a.go"}
	run(t, "session-start", map[string]any{"cwd": root, "source": "startup"})
	for _, command := range shown {
		if bash(command) == nil {
			t.Errorf("without the filter, %q went through", command)
		}
	}
	withGit(t, root)
	for _, command := range shown {
		if answer := bash(command); answer != nil {
			t.Errorf("%q: answer %v", command, answer)
		}
	}
	for _, command := range []string{
		"git show HEAD:a.go",
		"git show :a.go",
		"git show :0:x/b.go",
		"git show HEAD~1 :./a.go",
		"git diff --no-textconv",
		"git diff --binary",
		"git diff --no-index a.go x/b.go",
		"git log -L 1,5:a.go",
		"git log -p --no-textconv",
		"git stash show -p",
		"git cat-file -p HEAD:a.go",
		"git annotate a.go",
		"git grep F",
		"cat a.go",
	} {
		answer := bash(command)
		if answer == nil {
			t.Errorf("%q went through", command)
		} else if s := part(t, answer); s["permissionDecision"] != "deny" {
			t.Errorf("%q: answer %v", command, s)
		}
	}
	// The next session is not given a file for its environment: git shows
	// the real text again, and its commands are refused as before.
	t.Setenv("CLAUDE_ENV_FILE", "")
	s := part(t, run(t, "session-start", map[string]any{"cwd": root, "source": "startup"}))
	if note, _ := s["additionalContext"].(string); bash("git diff") == nil || !strings.Contains(note, "git diff --stat") {
		t.Errorf("without a file for the environment: note %q", note)
	}
}

// A diff that is sent to a file is a patch in the making, and a diff of
// compact text does not apply to the real files. Without the filter such a
// command was refused like any diff; with it, it would go through and leave
// a patch that nothing can use. It is refused, with the ways to keep a
// change. Output that is thrown away, or shown, is no patch.
func TestACompactDiffIsNotWrittenToAFile(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src, "notes.txt": "hi\n"})
	withGit(t, root)
	bash := func(command string) map[string]any {
		in := tool("Bash", map[string]any{"command": command})
		in["cwd"] = root
		return run(t, "pre-tool-use", in)
	}
	for _, command := range []string{
		"git diff > change.patch",
		"git diff HEAD~1 >> ../all.patch",
		"git show HEAD > last.diff",
		"git log -p -2 > log.txt",
		"cd . && git diff -- a.go >/tmp/a.patch 2>&1",
		"git diff --output=change.patch",
		"git show --output last.diff HEAD",
	} {
		answer := bash(command)
		if answer == nil {
			t.Errorf("%q went through", command)
			continue
		}
		s := part(t, answer)
		if why, _ := s["permissionDecisionReason"].(string); s["permissionDecision"] != "deny" || !strings.Contains(why, "patch") || !strings.Contains(why, "git format-patch") {
			t.Errorf("%q: answer %v", command, s)
		}
	}
	// In another repository the filter leaves files as they are, and a
	// diff of them is a patch like any other.
	other := t.TempDir()
	for _, command := range []string{
		"cd " + other + " && git diff > change.patch",
		"git -C " + other + " diff > change.patch",
		"git diff",
		"git diff 2>/dev/null",
		"git diff > /dev/null",
		"git diff 2>&1 | head -40",
		"git diff --stat > stat.txt",
		"git diff -- notes.txt > notes.patch",
		"git blame a.go > who.txt",
		"git format-patch -1 HEAD",
	} {
		if answer := bash(command); answer != nil {
			t.Errorf("%q: answer %v", command, answer)
		}
	}
}

// Whether git shows compact text is a matter of one session's shell: the
// one whose start set the filter in its environment. Another session in the
// same repository may have none, and neither has one whose start went
// wrong. Their git diff prints the real text, and stays refused.
func TestGitFilterIsOneSessionsOwn(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src})
	bash := func(session, command string) map[string]any {
		in := tool("Bash", map[string]any{"command": command})
		in["cwd"], in["session_id"] = root, session
		return run(t, "pre-tool-use", in)
	}
	envFile := filepath.Join(t.TempDir(), "env.sh")
	write(t, envFile, "")
	t.Setenv("CLAUDE_ENV_FILE", envFile)
	run(t, "session-start", map[string]any{"cwd": root, "source": "startup", "session_id": "with"})
	t.Setenv("CLAUDE_ENV_FILE", "")
	run(t, "session-start", map[string]any{"cwd": root, "source": "startup", "session_id": "without"})
	if answer := bash("with", "git diff"); answer != nil {
		t.Errorf("in the session that has the filter: answer %v", answer)
	}
	for _, session := range []string{"without", "never-started"} {
		if bash(session, "git diff") == nil {
			t.Errorf("git diff went through in the session %q, which has no filter", session)
		}
	}
	// A session that had the filter and starts again without it has lost it.
	run(t, "session-start", map[string]any{"cwd": root, "source": "resume", "session_id": "with"})
	if bash("with", "git diff") == nil {
		t.Error("git diff went through after the filter was lost")
	}
}

// A repository can name a filter of its own for its source files, and what
// it says goes before what laconic says. Named for another one, the files
// are shown through laconic all the same. Told to treat them as no text at
// all, git has nothing to filter: its commands stay refused.
func TestGitFilterAndARepositorysOwnAttributes(t *testing.T) {
	root := repo(t, map[string]string{"a.go": src, ".gitattributes": "*.go diff=golang\n"})
	envFile, _ := withGit(t, root)
	if got := sh(t, root, envFile, `git check-attr diff -- a.go; git config --get diff.golang.textconv`); !strings.HasPrefix(got, "a.go: diff: golang\n'") || !strings.HasSuffix(got, "' textconv\n") {
		t.Errorf("a shell command finds:\n%s", got)
	}
	if !exists(gitMarker(root, "")) {
		t.Error("the filter is off")
	}

	root = repo(t, map[string]string{"a.go": src, ".gitattributes": "*.go -diff\n"})
	envFile, note := withGit(t, root)
	if exists(gitMarker(root, "")) || strings.Contains(read(t, envFile), "textconv") || !strings.Contains(note, "git diff --stat") {
		t.Errorf("the filter is on for files git takes for no text: env %q, note %q", read(t, envFile), note)
	}
	in := tool("Bash", map[string]any{"command": "git diff"})
	in["cwd"] = root
	if run(t, "pre-tool-use", in) == nil {
		t.Error("git diff went through")
	}
}

// git takes one file of attributes for all of a user's repositories, the one
// core.attributesFile names, and laconic takes that setting for the session.
// What the user's own file says must go on holding there.
func TestGitFilterKeepsTheUsersOwnAttributes(t *testing.T) {
	// The file where git looks for it when nothing names one.
	home := t.TempDir()
	write(t, filepath.Join(home, "git", "attributes"), "*.txt diff=notes")
	t.Setenv("XDG_CONFIG_HOME", home)
	root := repo(t, map[string]string{"a.go": src, "notes.txt": "hi\n"})
	envFile, _ := withGit(t, root)
	if got := sh(t, root, envFile, `git check-attr diff -- a.go notes.txt`); got != "a.go: diff: laconic\nnotes.txt: diff: notes\n" {
		t.Errorf("with attributes of the user's:\n%s", got)
	}

	// A file the user's settings name.
	named := filepath.Join(t.TempDir(), "my attributes")
	write(t, named, "*.txt diff=mine\n")
	root = repo(t, map[string]string{"a.go": src, "notes.txt": "hi\n"})
	if out, err := exec.Command("git", "-C", root, "config", "core.attributesFile", named).CombinedOutput(); err != nil {
		t.Fatalf("git config: %v\n%s", err, out)
	}
	envFile, _ = withGit(t, root)
	if got := sh(t, root, envFile, `git check-attr diff -- a.go notes.txt`); got != "a.go: diff: laconic\nnotes.txt: diff: mine\n" {
		t.Errorf("with a file of attributes the settings name:\n%s", got)
	}
	// The session starts again: the file laconic wrote is not taken for
	// the user's and copied into itself.
	run(t, "session-start", map[string]any{"cwd": root, "source": "compact"})
	if got := read(t, filepath.Join(root, ".laconic", "gitattributes")); strings.Count(got, "diff=mine") != 1 || strings.Count(got, "diff=laconic") != 1 {
		t.Errorf("attributes after a second start:\n%s", got)
	}
}

// Words that go into shell code are quoted for it, whatever is in them.
func TestShellQuoting(t *testing.T) {
	for _, word := range []string{"/usr/bin/laconic", "/home/a b/it's/la\"co$nic`x`\\", ""} {
		out, err := exec.Command("sh", "-c", "printf %s "+quote(word)).Output()
		if err != nil || string(out) != word {
			t.Errorf("quote(%q) = %s, which sh reads as %q (%v)", word, quote(word), out, err)
		}
	}
}
