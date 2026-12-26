package hook

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/stgleb/laconic/internal/mirror"
	"github.com/stgleb/laconic/plugin"
)

// git as a way to look at a change.
//
// A diff is how an agent looks over what it did. git prints the real text of
// a file, so git diff was refused, and the agent read whole copies again to
// see a change of a few lines. git can be told to turn a file into other
// text before it compares or shows it: a textconv filter. With laconic as
// that filter a diff is a diff of compact text.
//
// The filter is set for the shell commands of the session and for nothing
// else. Claude Code gives a SessionStart hook a file, CLAUDE_ENV_FILE, and
// runs what is in it as shell code before every command. git takes settings
// from the environment, so nothing is written to the repository's config or
// the user's, and git in the user's own terminal shows what it always did.

// Textconv writes the file at path to out in compact form: what git shows in
// place of the file when laconic is its filter. git names the file itself or
// a temporary copy of the same name. A file that no plugin takes, or that
// cannot be minified, is written as it is.
//
// root is the repository the filter was set for. The setting is in the
// environment of a session's shell, and so holds wherever that shell runs
// git: in another repository, or another work tree of this one. Their files
// the agent reads as they are. git runs a filter at the top of the work tree
// it shows, so anywhere but in root a file is written as it is.
func Textconv(root, path string, out io.Writer) error {
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if here, err := os.Stat("."); err != nil {
		return err
	} else if there, err := os.Stat(root); err != nil || !os.SameFile(here, there) {
		_, err = out.Write(src)
		return err
	}
	// The layout is the one the copies have: what git shows is what a Read
	// of the file shows.
	var opt plugin.Options
	if r, _ := mirror.OpenDefault(root); r != nil {
		opt = plugin.Options{KeepLines: r.Options.KeepLines}
	}
	for _, name := range plugin.Names() {
		if p, _ := plugin.Get(name); p.Match(filepath.ToSlash(path)) {
			if min, _, err := p.Minify(src, nil, opt); err == nil {
				src = min
			}
			break
		}
	}
	_, err = out.Write(src)
	return err
}

// The driver git is told to show source files with, and the file that says
// for which files.
const driver = "laconic"

func gitAttrs(root string) string { return filepath.Join(root, mirror.Dir, "gitattributes") }

// gitMarker is the file that says that a session's shell commands find
// laconic as git's filter. That is a matter of one session: the filter is
// in the environment its start was given a file for. Another session in the
// same repository may have none, and a session whose start went wrong has
// none either; for them git prints the real text.
func gitMarker(root, session string) string {
	name := fileName(session)
	if name == "" {
		name = "_" // an event that does not say which session it is from
	}
	return filepath.Join(root, mirror.Dir, "filtered", name)
}

// driverName matches what git reports for a file that is to be shown by a
// named driver, as against "set", "unset" and "unspecified".
var driverName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// gitFilter makes laconic the filter git shows the mirrored files through,
// in the shell commands of the session that is starting. It reports whether
// it did; the shell guard then lets diff, show, log -p and blame through,
// in that session.
//
// It needs the file Claude Code gives a hook for the session's environment,
// and every mirrored file must come out as one git shows by a driver: a
// repository whose own attributes take its source files for no text at all
// is left as it is, and so are its git commands.
func gitFilter(root string, r *mirror.Repo, session string) bool {
	marker := gitMarker(root, session)
	on := setGitFilter(root, r) && os.MkdirAll(filepath.Dir(marker), 0o755) == nil && os.WriteFile(marker, nil, 0o644) == nil
	if !on {
		os.Remove(marker)
	}
	// Sessions long over leave their files behind.
	entries, _ := os.ReadDir(filepath.Dir(marker))
	for _, e := range entries {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > toldAge {
			os.Remove(filepath.Join(filepath.Dir(marker), e.Name()))
		}
	}
	return on
}

func setGitFilter(root string, r *mirror.Repo) bool {
	envFile := os.Getenv("CLAUDE_ENV_FILE")
	self, err := os.Executable()
	if envFile == "" || err != nil {
		return false
	}
	var lines []string
	for _, p := range r.Plugins {
		if named, ok := p.(plugin.Patterned); ok {
			for _, pattern := range named.Patterns() {
				lines = append(lines, pattern+" diff="+driver)
			}
		}
	}
	if len(lines) == 0 {
		return false
	}
	// The file takes the place of the user's own, for the session, so what
	// that one says comes first.
	attrs := userAttributes(root) + "# laconic: source files are shown in compact form\n" + strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(gitAttrs(root), []byte(attrs), 0o644); err != nil {
		return false
	}
	// What a repository's own attributes say goes before this file. A
	// driver named there is given the filter as well.
	drivers := []string{driver}
	var files bytes.Buffer
	for _, rel := range r.Sorted() {
		if r.Files[rel].Status == mirror.Mirrored {
			files.WriteString(rel + "\x00")
		}
	}
	check := exec.Command("git", "-C", root, "-c", "core.attributesFile="+gitAttrs(root), "check-attr", "-z", "--stdin", "diff")
	check.Stdin = &files
	found, err := check.Output()
	if err != nil {
		return false
	}
	// For each file: its path, the attribute, and what it is set to.
	fields := strings.Split(strings.TrimSuffix(string(found), "\x00"), "\x00")
	for i := 2; i < len(fields); i += 3 {
		if !driverName.MatchString(fields[i]) || fields[i] == "set" || fields[i] == "unset" || fields[i] == "unspecified" {
			return false
		}
		if !slices.Contains(drivers, fields[i]) {
			drivers = append(drivers, fields[i])
		}
	}

	// git runs the filter through the shell, with the file's path after it.
	filter := quote(self) + " -C " + quote(root) + " textconv"
	var block strings.Builder
	block.WriteString("# laconic: git shows source files in compact form (diff, show, log -p, blame)\n")
	block.WriteString("if [ -z \"${LACONIC_GIT:-}\" ]; then\n\tLACONIC_GIT=1\n\tlaconic_n=${GIT_CONFIG_COUNT:-0}\n")
	set := func(key, value string) {
		block.WriteString("\texport \"GIT_CONFIG_KEY_$laconic_n\"=" + quote(key) + " \"GIT_CONFIG_VALUE_$laconic_n\"=" + quote(value) + "\n\tlaconic_n=$((laconic_n+1))\n")
	}
	for _, d := range drivers {
		set("diff."+d+".textconv", filter)
	}
	set("core.attributesFile", gitAttrs(root))
	block.WriteString("\texport GIT_CONFIG_COUNT=$laconic_n\n\tunset laconic_n\nfi\n")

	// The session starts again after a compaction, with the same file.
	if had, _ := os.ReadFile(envFile); !bytes.Contains(had, []byte(block.String())) {
		f, err := os.OpenFile(envFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return false
		}
		_, err = f.WriteString(block.String())
		if cerr := f.Close(); err != nil || cerr != nil {
			return false
		}
	}
	return true
}

// userAttributes returns the attributes the user has set for all their
// repositories, which core.attributesFile names: the setting laconic takes
// for the session.
func userAttributes(root string) string {
	path := ""
	if out, err := exec.Command("git", "-C", root, "config", "--type=path", "--get", "core.attributesFile").Output(); err == nil {
		path = strings.TrimSpace(string(out))
	} else if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		path = filepath.Join(dir, "git", "attributes")
	} else if home, err := os.UserHomeDir(); err == nil {
		path = filepath.Join(home, ".config", "git", "attributes")
	}
	if path == "" || path == gitAttrs(root) {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 || len(data) > 1<<20 {
		return ""
	}
	return strings.TrimRight(string(data), "\n") + "\n"
}

// quote writes a word so that a POSIX shell reads it back as it is.
func quote(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}
