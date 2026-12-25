// Package e2e runs the built laconic binary against a copy of this
// repository's own source code.
package e2e

import (
	"bytes"
	"go/scanner"
	"go/token"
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
		min := read(t, root, ".laconic", "mirror", rel)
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
	if !bytes.Contains(read(t, mirror), []byte("func added()int{return 42}")) {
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
	if _, err := os.Stat(filepath.Join(root, ".laconic", "rejected", rel)); err != nil {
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
			n += len(read(t, root, ".laconic", "mirror", rel))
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
	mirror := filepath.Join(root, ".laconic", "mirror", rel)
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
