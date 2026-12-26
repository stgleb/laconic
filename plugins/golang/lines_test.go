package golang

import (
	"reflect"
	"strings"
	"testing"
)

// A compiler names a place by the line of the real file. Lines says where
// that code is in a copy, whatever the copy's layout.
func TestLines(t *testing.T) {
	// mergeBase: 4 package, 6 import, 9 func A, 10 x, 11 a comment, 12 y,
	// 13 return, 14 }, 18 func B, 19 its call, 23 func C, and no line 24.
	min, _ := minify(t, mergeBase)
	if want := "package p\nimport\"fmt\"\nfunc A()int{\nx:=1\ny:=2\nreturn x+y}\nfunc B(){\nfmt.Println(\"b\")}\nfunc C(){}\n"; min != want {
		t.Fatalf("copy = %q", min)
	}
	got, err := p.Lines([]byte(mergeBase), []byte(min), []int{1, 4, 9, 10, 11, 12, 13, 14, 17, 19, 23, 24, 99, 0, -3})
	if want := []int{1, 1, 3, 4, 5, 5, 6, 6, 7, 8, 9, 0, 0, 0, 0}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Lines = %v, %v\n    want %v", got, err, want)
	}

	// A copy as an agent left it: laid out by hand, with comments of its own.
	kept := "package p\n\nimport \"fmt\"\n\n// mine\nfunc A() int {\n\tx := 1\n\ty := 2 // two\n\treturn x + y\n}\nfunc B(){fmt.Println(\"b\")}\nfunc C(){}\n"
	got, err = p.Lines([]byte(mergeBase), []byte(kept), []int{9, 13, 19, 23})
	if want := []int{6, 9, 11, 12}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("a kept copy: Lines = %v, %v, want %v", got, err, want)
	}

	// With short names a copy starts with a line of its own.
	short, _ := shorten(t, namedBase, nil)
	if !strings.HasPrefix(short, namesPrefix) {
		t.Fatalf("copy = %q", short)
	}
	got, err = p.Lines([]byte(namedBase), []byte(short), []int{2, 8, 9})
	if want := []int{2, 4, 5}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("short names: Lines = %v, %v, want %v\n%s", got, err, want, short)
	}

	// A copy of other code has no lines to give.
	if got, err := p.Lines([]byte(mergeBase), []byte("package p\nfunc A(){}\n"), []int{9}); err == nil {
		t.Errorf("other code: Lines = %v", got)
	}
}
