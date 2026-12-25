package mirror

import (
	"os"
	"path/filepath"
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

func TestSyncAndVerify(t *testing.T) {
	root := t.TempDir()
	clean := "package a\n\nfunc F() int {\n\treturn 1\n}\n"
	write(t, root, "a/a.go", clean)
	write(t, root, "b.go", "package b\nfunc  G( ) { }\n") // not gofmt-clean
	write(t, root, "notes.txt", "hi")

	if _, err := Open(root, false); err == nil {
		t.Fatal("Open without config should fail")
	}
	r, err := Open(root, true)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := r.Sync(); err != nil || n != 2 {
		t.Fatalf("Sync = %d, %v", n, err)
	}
	if r.Files["a/a.go"].Status != Mirrored || r.Files["b.go"].Status != Passthrough || r.Files["notes.txt"] != nil {
		t.Fatalf("statuses: %+v", r.Files)
	}
	min, _ := os.ReadFile(r.MirrorPath("a/a.go"))
	if string(min) != "package a\n\nfunc F()int{\nreturn 1\n}\n" {
		t.Fatalf("mirror: %q", min)
	}
	if _, err := os.Stat(r.MirrorPath("b.go")); err == nil {
		t.Fatal("passthrough file has a mirror copy")
	}
	if bad := r.Verify(); len(bad) != 0 {
		t.Fatal(bad)
	}

	// Reopen: nothing to do. Then change, damage and delete.
	r, _ = Open(root, false)
	if n, _ := r.Sync(); n != 0 {
		t.Fatalf("second Sync = %d", n)
	}
	write(t, root, "a/a.go", "package a\n\nfunc F() int {\n\treturn 2\n}\n")
	if bad := r.Verify(); len(bad) != 1 {
		t.Fatal(bad)
	}
	if n, _ := r.Sync(); n != 1 {
		t.Fatalf("Sync after edit = %d", n)
	}
	os.WriteFile(r.MirrorPath("a/a.go"), []byte("junk"), 0o644)
	if n, _ := r.Sync(); n != 1 || len(r.Verify()) != 0 {
		t.Fatal("damaged mirror not rebuilt")
	}
	os.Remove(filepath.Join(root, "a/a.go"))
	r.Sync()
	if _, err := os.Stat(r.MirrorPath("a/a.go")); err == nil || r.Files["a/a.go"] != nil {
		t.Fatal("deleted file left behind")
	}
}

func TestSyncRestoresEditedMirror(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.go", "package a\n\nfunc F() int {\n\treturn 1\n}\n")
	r, _ := Open(root, true)
	r.Sync()
	os.WriteFile(r.MirrorPath("a.go"), []byte("package a\n\nfunc F()int{\nif true {return 2}\nreturn 1\n}\n"), 0o644)
	if _, err := r.Sync(); err != nil || len(r.Restored) != 1 || len(r.Warnings) != 0 {
		t.Fatalf("Sync: %v %v %v", err, r.Restored, r.Warnings)
	}
	got, _ := os.ReadFile(filepath.Join(root, "a.go"))
	if want := "package a\n\nfunc F() int {\n\tif true {\n\t\treturn 2\n\t}\n\treturn 1\n}\n"; string(got) != want {
		t.Fatalf("original:\n%s", got)
	}
	if bad := r.Verify(); len(bad) != 0 {
		t.Fatal(bad)
	}

	// An unparsable mirror edit is set aside and the original left alone.
	os.WriteFile(r.MirrorPath("a.go"), []byte("package a\nfunc {"), 0o644)
	r.Sync()
	after, _ := os.ReadFile(filepath.Join(root, "a.go"))
	kept, _ := os.ReadFile(filepath.Join(root, Dir, "rejected", "a.go"))
	if string(after) != string(got) || len(r.Warnings) != 1 || string(kept) != "package a\nfunc {" || len(r.Verify()) != 0 {
		t.Fatalf("warnings %v, kept %q", r.Warnings, kept)
	}
}
