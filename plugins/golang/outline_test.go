package golang

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/stgleb/laconic/plugin"
)

// outlined has one of each kind of declaration, and a function long enough
// for the cases of its switch to be listed.
func outlined() string {
	var b strings.Builder
	b.WriteString(`// Package a is a test.
package a

import (
	"fmt"
	"os"
)

// T is a type.
type T struct {
	A int
	B string
}

type I interface {
	F(a int, b string) (int, error)
}

type N int

var (
	x = 1
	y = 2
)

var m = map[string]int{
	"a": 1,
}

// F does things.
func (t *T) F(a int, b string) (int, error) {
	fmt.Println(a, os.Args)
	return a, nil
}

func short() int { return 1 }

// long has a switch.
func long(n int) int {
	switch n {
	case 1, 2:
		n++
		n++
		n++
	case 3:
		n--
	default:
		n = 0
		n += 2
		n += 3
	}
`)
	for i := 0; i < 70; i++ {
		fmt.Fprintf(&b, "\tn += %d\n", i)
	}
	b.WriteString("\treturn n\n}\n")
	return b.String()
}

func TestOutline(t *testing.T) {
	min, _, err := Plugin{}.Minify([]byte(outlined()), nil, plugin.Options{})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(min), "\n")
	// at is the number of the first line of the copy that begins so.
	at := func(start string) int {
		t.Helper()
		for i, l := range lines {
			if strings.HasPrefix(l, start) {
				return i + 1
			}
		}
		t.Fatalf("no line of the copy begins %q:\n%s", start, min)
		return 0
	}
	got, err := Plugin{}.Outline(min)
	if err != nil {
		t.Fatal(err)
	}
	want := []plugin.Decl{
		{First: 1, Last: 1, Head: "package a"},
		{First: at("import("), Last: at(`"os")`), Head: "import(…)"},
		{First: at("type T struct{"), Last: at("B string}"), Head: "type T struct{…}"},
		{First: at("type I interface{"), Last: at("F(a int,b string)(int,error)}"), Head: "type I interface{…}"},
		{First: at("type N int"), Last: at("type N int"), Head: "type N int"},
		{First: at("var("), Last: at("y=2)"), Head: "var(…)"},
		{First: at("var m="), Last: at(`"a":1,}`), Head: "var m=map[string]int{"},
		{First: at("func(t*T)F("), Last: at("return a,nil}"), Head: "func(t*T)F(a int,b string)(int,error)"},
		// A declaration of one line is its own heading.
		{First: at("func short()"), Last: at("func short()"), Head: "func short()int{return 1}"},
		{First: at("func long("), Last: at("return n}"), Head: "func long(n int)int"},
		// A case of three lines or more is worth going to by itself.
		{First: at("case 1,2:"), Last: at("case 3:") - 1, Head: "case 1,2:", Inner: true},
		{First: at("default:"), Last: at("n+=3}"), Head: "default:", Inner: true},
	}
	if !reflect.DeepEqual(got, want) {
		for i := 0; i < len(got) || i < len(want); i++ {
			var g, w any
			if i < len(got) {
				g = got[i]
			}
			if i < len(want) {
				w = want[i]
			}
			if !reflect.DeepEqual(g, w) {
				t.Errorf("entry %d: got %+v, want %+v", i, g, w)
			}
		}
		t.Logf("the copy:\n%s", strings.Join(lines[:min0(len(lines), 40)], "\n"))
	}
}

func min0(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// A function of ordinary length is one entry: its cases are found by
// reading it.
func TestOutlineLeavesAShortFunctionWhole(t *testing.T) {
	src := "package a\n\nfunc f(n int) int {\n\tswitch n {\n\tcase 1:\n\t\tn++\n\t\tn++\n\t\tn++\n\t}\n\treturn n\n}\n"
	min, _, err := Plugin{}.Minify([]byte(src), nil, plugin.Options{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Plugin{}.Outline(min)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].Head != "func f(n int)int" || got[1].Inner {
		t.Errorf("outline = %+v", got)
	}
}

// A copy that an edit left broken has no outline; the caller serves it as it is.
func TestOutlineOfTextThatDoesNotParse(t *testing.T) {
	if got, err := (Plugin{}).Outline([]byte("package a\nfunc f({\n")); err == nil {
		t.Errorf("outline = %+v, no error", got)
	}
}

// A copy in the layout an agent wrote, not the compact one, is outlined too.
func TestOutlineOfACopyAsWritten(t *testing.T) {
	got, err := Plugin{}.Outline([]byte("package a\n\nfunc f() int {\n\treturn 1\n}\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []plugin.Decl{{First: 1, Last: 1, Head: "package a"}, {First: 3, Last: 5, Head: "func f() int"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("outline = %+v, want %+v", got, want)
	}
}

// outlineHolds checks the outline of a copy for what every outline must
// hold: an entry lies in the file and has a heading, declarations follow one
// another, a part lies inside the declaration before it, and a function's
// heading is what its lines begin with.
func outlineHolds(t *testing.T, path string, min []byte) {
	t.Helper()
	decls, err := Plugin{}.Outline(min)
	if err != nil {
		t.Errorf("%s: %v", path, err)
		return
	}
	lines := strings.Split(string(min), "\n")
	var outer plugin.Decl
	for i, d := range decls {
		switch {
		case d.First < 1 || d.Last < d.First || d.Last > len(lines) || d.Head == "" || strings.Contains(d.Head, "\n"):
			t.Errorf("%s: entry %d is %+v, in a copy of %d lines", path, i, d, len(lines))
			return
		case d.Inner && (d.First <= outer.First || d.Last > outer.Last || outer.Last-outer.First+1 <= longFunc):
			t.Errorf("%s: part %+v does not lie in %+v", path, d, outer)
			return
		case !d.Inner && d.First < outer.Last:
			t.Errorf("%s: %+v begins before %+v ends", path, d, outer)
			return
		}
		if !d.Inner {
			outer = d
			head := strings.TrimSuffix(d.Head, "…")
			if strings.HasPrefix(head, "func") && !strings.Contains(oneLine(strings.Join(lines[d.First-1:d.Last], "\n")), head) {
				t.Errorf("%s: the lines %d to %d do not hold the heading %q", path, d.First, d.Last, d.Head)
				return
			}
		}
	}
	if len(decls) == 0 || !strings.HasPrefix(decls[0].Head, "package ") {
		t.Errorf("%s: the outline does not begin with the package: %+v", path, decls)
	}
}

// A //line comment tells the compiler to count from another number. The
// outline's lines are the copy's own, whatever such a comment says.
func TestOutlineCountsTheCopysOwnLines(t *testing.T) {
	src := "package a\n\nvar x = 1\n\n//line gen.go:1000000\nfunc f() int {\n\tx++\n\treturn x\n}\n"
	min, _, err := Plugin{}.Minify([]byte(src), nil, plugin.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(min), "//line gen.go:1000000\n") {
		t.Fatalf("the copy lost its //line comment: %q", min)
	}
	outlineHolds(t, "a.go", min)
	got, err := Plugin{}.Outline(min)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(min), "\n")
	last := got[len(got)-1]
	if last.Head != "func f()int" || lines[last.First-1] != "func f()int{" || lines[last.Last-1] != "return x}" {
		t.Errorf("outline = %+v of\n%s", got, min)
	}
}
