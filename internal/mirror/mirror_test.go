package mirror

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/stgleb/laconic/plugins/golang"
)

func write(t *testing.T, root, rel, text string) {
	t.Helper()
	path := filepath.Join(root, rel)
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

const clean = "package a\n\n// F returns one.\nfunc F() int {\n\treturn 1 // one\n}\n"

func TestSyncAndVerify(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a/a.go", clean)
	write(t, root, "b.go", "package b\nfunc  G( ) { }\n") // not gofmt-formatted: still mirrored
	write(t, root, "c.go", "package c\nvar s = \"open\n") // does not scan
	write(t, root, "notes.txt", "hi")

	if _, err := Open(root, false); err == nil {
		t.Fatal("Open without config should fail")
	}
	r, err := Open(root, true)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := r.Sync(); err != nil || n != 3 {
		t.Fatalf("Sync = %d, %v", n, err)
	}
	if r.Files["a/a.go"].Status != Mirrored || r.Files["b.go"].Status != Mirrored ||
		r.Files["c.go"].Status != Passthrough || r.Files["notes.txt"] != nil {
		t.Fatalf("statuses: %+v", r.Files)
	}
	if got := read(t, r.MirrorPath("a/a.go")); got != "package a;func F()int{return 1}\n" {
		t.Fatalf("mirror: %q", got)
	}
	if got := read(t, r.MirrorPath("b.go")); got != "package b;func G(){}\n" {
		t.Fatalf("mirror: %q", got)
	}
	if _, err := os.Stat(r.MirrorPath("c.go")); err == nil {
		t.Fatal("passthrough file has a mirror copy")
	}
	if bad := r.Verify(); len(bad) != 0 {
		t.Fatal(bad)
	}

	// Reopen: nothing to do, unless asked to rebuild.
	r, _ = Open(root, false)
	if n, _ := r.Sync(); n != 0 {
		t.Fatalf("second Sync = %d", n)
	}
	if n, _ := r.Rebuild(); n != 3 {
		t.Fatalf("Rebuild = %d", n)
	}

	// Original changed; restore table lost; original deleted.
	write(t, root, "a/a.go", strings.Replace(clean, "1", "2", 1))
	if bad := r.Verify(); len(bad) != 1 {
		t.Fatal(bad)
	}
	if n, _ := r.Sync(); n != 1 || len(r.Verify()) != 0 {
		t.Fatalf("Sync after edit = %d", n)
	}
	os.Remove(r.MapPath("b.go"))
	if bad := r.Verify(); len(bad) != 1 {
		t.Fatal(bad)
	}
	if n, _ := r.Sync(); n != 1 || len(r.Verify()) != 0 {
		t.Fatal("lost restore table not rebuilt")
	}
	if got := read(t, filepath.Join(root, "b.go")); got != "package b\nfunc  G( ) { }\n" {
		t.Fatalf("unformatted original was touched: %q", got)
	}
	os.Remove(filepath.Join(root, "a/a.go"))
	r.Sync()
	_, err1 := os.Stat(r.MirrorPath("a/a.go"))
	_, err2 := os.Stat(r.MapPath("a/a.go"))
	if err1 == nil || err2 == nil || r.Files["a/a.go"] != nil {
		t.Fatal("deleted file left behind")
	}
}

func TestSyncMergesEditedMirror(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.go", clean)
	r, _ := Open(root, true)
	r.Sync()
	orig := filepath.Join(root, "a.go")

	os.WriteFile(r.MirrorPath("a.go"), []byte("package a;func F()int{if true{return 2};return 1}\n"), 0o644)
	if _, err := r.Sync(); err != nil || len(r.Restored) != 1 || len(r.Warnings) != 0 {
		t.Fatalf("Sync: %v %v %v", err, r.Restored, r.Warnings)
	}
	merged := "package a\n\n// F returns one.\nfunc F() int {\n\tif true {\n\t\treturn 2\n\t}\n\treturn 1 // one\n}\n"
	if got := read(t, orig); got != merged {
		t.Fatalf("original:\n%s", got)
	}
	if bad := r.Verify(); len(bad) != 0 {
		t.Fatal(bad)
	}

	// An edit that does not parse is set aside; the original is left alone.
	os.WriteFile(r.MirrorPath("a.go"), []byte("package a;func {"), 0o644)
	r.Sync()
	rejected := filepath.Join(root, Dir, "rejected", "a.go")
	if read(t, orig) != merged || len(r.Warnings) != 1 || read(t, rejected) != "package a;func {" || len(r.Verify()) != 0 {
		t.Fatalf("warnings %v", r.Warnings)
	}

	// Both sides changed: the original wins and the mirror edit is saved.
	os.WriteFile(r.MirrorPath("a.go"), []byte("package a;func F()int{return 3}\n"), 0o644)
	write(t, root, "a.go", clean)
	r.Sync()
	if read(t, orig) != clean || len(r.Warnings) != 1 || !strings.Contains(read(t, rejected), "return 3") || len(r.Verify()) != 0 {
		t.Fatalf("warnings %v", r.Warnings)
	}
}

const counted = "package p\n\n// F sums.\nfunc F(values []int) int {\n\ttotal := 0\n\tfor _, v := range values {\n\t\ttotal += v\n\t}\n\tif total > 9 {\n\t\ttotal = 9\n\t}\n\treturn total // done\n}\n"

func TestSyncShortNames(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.go", counted)
	write(t, root, ConfigFile, `{"plugins":["go"],"shortNames":true}`)
	r, err := Open(root, false)
	if err != nil {
		t.Fatal(err)
	}
	r.Sync()
	orig, copy := filepath.Join(root, "a.go"), r.MirrorPath("a.go")
	const body = "package p;func F(values[]int)int{a:=0;for _,v:=range values{a+=v};if a>9{a=9};return a}\n"
	if got := read(t, copy); got != "//laconic:names a=total\n"+body {
		t.Fatalf("mirror: %q", got)
	}
	if bad := r.Verify(); len(bad) != 0 {
		t.Fatal(bad)
	}

	// An edit made through a short form reaches the original under its name.
	write(t, root, filepath.Join(Dir, "mirror", "a.go"), strings.Replace(read(t, copy), "a=9", "a=8", 1))
	if _, err := r.Sync(); err != nil || len(r.Restored) != 1 || len(r.Warnings) != 0 {
		t.Fatalf("Sync: %v %v %v", err, r.Restored, r.Warnings)
	}
	merged := strings.Replace(counted, "total = 9", "total = 8", 1)
	if got := read(t, orig); got != merged {
		t.Fatalf("original:\n%s", got)
	}

	// A rebuild keeps the short forms a copy has; only init ranks afresh.
	const more = " + len(values) + len(values) + len(values) + len(values) + len(values) // done"
	write(t, root, "a.go", strings.Replace(merged, " // done", more, 1))
	r.Sync()
	if got := read(t, copy); !strings.HasPrefix(got, "//laconic:names a=total b=values\n") {
		t.Fatalf("after the original changed: %q", got)
	}
	r.Rebuild()
	if got := read(t, copy); !strings.HasPrefix(got, "//laconic:names a=values b=total\n") {
		t.Fatalf("after a rebuild of everything: %q", got)
	}
	if bad := r.Verify(); len(bad) != 0 {
		t.Fatal(bad)
	}

	// Without its table an edited copy cannot be read back: it is set aside.
	before := read(t, orig)
	edited := strings.Replace(read(t, copy), "b=8", "b=7", 1)
	write(t, root, filepath.Join(Dir, "mirror", "a.go"), edited)
	os.Remove(r.MapPath("a.go"))
	r.Sync()
	rejected := filepath.Join(root, Dir, "rejected", "a.go")
	if read(t, orig) != before || len(r.Restored) != 0 || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "restore table") || read(t, rejected) != edited || len(r.Verify()) != 0 {
		t.Fatalf("restored %v, warnings %v", r.Restored, r.Warnings)
	}
}
