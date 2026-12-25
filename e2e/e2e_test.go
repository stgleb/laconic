// Package e2e runs the built laconic binary against a copy of this
// repository's own source code.
package e2e

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var bin string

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
		min := read(t, root, ".laconic", "mirror", rel)
		if len(min) >= len(src) {
			t.Errorf("%s: mirror is not smaller (%d >= %d)", rel, len(min), len(src))
		}
		if bytes.Count(min, []byte("\n")) != bytes.Count(src, []byte("\n")) {
			t.Errorf("%s: line count changed", rel)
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
		if err := os.WriteFile(dst, read(t, root, ".laconic", "mirror", rel), 0o644); err != nil {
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
	mirror := filepath.Join(root, ".laconic", "mirror", rel)

	// A valid edit: verify notices, sync repairs.
	edited := append(read(t, orig), "\nfunc added() int {\n\treturn 42\n}\n"...)
	os.WriteFile(orig, edited, 0o644)
	if out, code := laconic(t, root, "verify"); code != 1 || !strings.Contains(out, rel) {
		t.Fatalf("verify after edit: exit %d\n%s", code, out)
	}
	if out := mustRun(t, root, "sync"); !strings.HasPrefix(out, "1 file(s) updated") {
		t.Fatalf("sync: %s", out)
	}
	if !bytes.Contains(read(t, mirror), []byte("func added()int{\nreturn 42\n}")) {
		t.Error("mirror does not hold the edit")
	}
	mustRun(t, root, "verify")
	if out := mustRun(t, root, "sync"); !strings.HasPrefix(out, "0 file(s) updated") {
		t.Fatalf("second sync: %s", out)
	}

	// A broken edit: the file is served unchanged and its mirror removed.
	os.WriteFile(orig, append(edited, "func {\n"...), 0o644)
	mustRun(t, root, "sync")
	if _, err := os.Stat(mirror); err == nil {
		t.Error("unparsable file still has a mirror copy")
	}
	if out := mustRun(t, root, "status"); !strings.Contains(out, "unchanged: "+rel) {
		t.Errorf("status does not list the broken file:\n%s", out)
	}

	// Fixed again, then a damaged mirror, then a deleted original.
	os.WriteFile(orig, edited, 0o644)
	mustRun(t, root, "sync")
	os.WriteFile(mirror, []byte("junk"), 0o644)
	if _, code := laconic(t, root, "verify"); code != 1 {
		t.Error("verify accepted a damaged mirror")
	}
	mustRun(t, root, "sync")
	mustRun(t, root, "verify")
	os.Remove(orig)
	mustRun(t, root, "sync")
	if _, err := os.Stat(mirror); err == nil {
		t.Error("mirror of a deleted file was left behind")
	}
	mustRun(t, root, "verify")
}
