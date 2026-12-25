package golang

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMinifyGolden(t *testing.T) {
	src := "package p\n\nimport \"fmt\"\n\n// Start runs it.\nfunc (s *Server) Start(ctx context.Context) error {\n\tif err := s.init(ctx); err != nil {\n\t\treturn fmt.Errorf(\"init: %w\", err) // wrap\n\t}\n\treturn nil\n}\n"
	want := "package p\n\nimport\"fmt\"\n\n// Start runs it.\nfunc(s*Server)Start(ctx context.Context)error{\nif err:=s.init(ctx);err!=nil{\nreturn fmt.Errorf(\"init: %w\",err)// wrap\n}\nreturn nil\n}\n"
	got, err := Plugin{}.Minify([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	back, err := Plugin{}.Restore(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(back) != src {
		t.Fatalf("round trip:\n%s", back)
	}
}

func TestMinifyKeepsNeededSpaces(t *testing.T) {
	cases := map[string]string{
		"a - -b":        "a- -b",
		"a + +b":        "a+ +b",
		"x < -y":        "x< -y",
		"a / *p":        "a/ *p",
		"a & ^b":        "a& ^b",
		"a &^ b":        "a&^b",
		"c <- v":        "c<-v",
		"x := 1 .f":     "x:=1 .f",
		"s := `a\t  b`": "s:=`a\t  b`",
	}
	for in, want := range cases {
		got, err := Plugin{}.Minify([]byte(in))
		if err != nil {
			t.Errorf("%q: %v", in, err)
		} else if string(got) != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestMinifyRejects(t *testing.T) {
	for _, in := range []string{"package p\r\n", "x := \"open"} {
		if _, err := (Plugin{}).Minify([]byte(in)); err == nil {
			t.Errorf("%q: no error", in)
		}
	}
}

// TestStdlibRoundTrip minifies the Go standard library. Minify checks token
// equality itself; here we also count how many gofmt-clean files round-trip.
func TestStdlibRoundTrip(t *testing.T) {
	root := filepath.Join(runtime.GOROOT(), "src")
	if testing.Short() {
		root = filepath.Join(root, "net")
	}
	var clean, ok, minErr int
	var in, out int64
	var misses []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.Contains(path, "testdata") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if f, err := (Plugin{}).Restore(src); err != nil || !bytes.Equal(f, src) {
			return nil // not gofmt-clean: out of scope
		}
		clean++
		min, err := Plugin{}.Minify(src)
		if err != nil {
			minErr++
			t.Errorf("%s: %v", path, err)
			return nil
		}
		if bytes.Count(min, []byte("\n")) != bytes.Count(src, []byte("\n")) {
			t.Errorf("%s: line count changed", path)
		}
		if back, err := (Plugin{}).Restore(min); err == nil && bytes.Equal(back, src) {
			ok++
			in += int64(len(src))
			out += int64(len(min))
		} else if len(misses) < 5 {
			misses = append(misses, path)
		}
		return nil
	})
	if clean == 0 {
		t.Skip("no Go sources found")
	}
	t.Logf("gofmt-clean files: %d, round-trip: %d (%.1f%%), bytes %d -> %d (-%.1f%%)",
		clean, ok, 100*float64(ok)/float64(clean), in, out, 100*float64(in-out)/float64(in))
	t.Logf("sample misses: %v", misses)
	if float64(ok) < 0.99*float64(clean) {
		t.Errorf("only %d of %d files round-trip", ok, clean)
	}
}

func TestCommentPlacementRoundTrips(t *testing.T) {
	src := "package p\n\n// F does it.\n//\n//\tcode\nfunc F(x int) {\n\t// lead\n\tswitch x {\n\tcase 1:\n\t\tf()\n\t\t// tail of case 1\n\t// about case 2\n\tcase 2:\n\t}\n}\n\ntype T struct {\n\t// A is a field.\n\t//  two spaces kept\n\tA int\n}\n"
	min, err := Plugin{}.Minify([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	back, err := Plugin{}.Restore(min)
	if err != nil {
		t.Fatal(err)
	}
	if string(back) != src {
		t.Fatalf("minified:\n%s\nrestored:\n%s", min, back)
	}
}
