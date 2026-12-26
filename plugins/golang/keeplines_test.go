package golang

import (
	"strings"
	"testing"

	"github.com/stgleb/laconic/plugin"
)

var keepLines = plugin.Options{KeepLines: true}

const linesSrc = `// Package p does things.
package p

import (
	"fmt" // for printing

	"os"
)

// T is a thing.
type T struct {
	Name    string // its name
	Counter int
}

// F prints.
func F(a int,
	b string) error {
	// say it
	fmt.Println(a, b) // twice

	if a > 0 {
		return nil /* done */
	}
	return os.ErrInvalid
}
`

func TestKeepLinesDropsCommentsAndBlankLinesOnly(t *testing.T) {
	want := `package p
import (
	"fmt"
	"os"
)
type T struct {
	Name    string
	Counter int
}
func F(a int,
	b string) error {
	fmt.Println(a, b)
	if a > 0 {
		return nil
	}
	return os.ErrInvalid
}
`
	min, table, err := p.Minify([]byte(linesSrc), nil, keepLines)
	if err != nil {
		t.Fatal(err)
	}
	if string(min) != want {
		t.Errorf("copy:\n%s\nwant:\n%s", min, want)
	}
	if back, err := p.Restore(min, table); err != nil || string(back) != linesSrc {
		t.Errorf("restore: %v\n%s", err, back)
	}
}

func TestKeepLinesWithACommentOnTheLine(t *testing.T) {
	src := "package p\n\nfunc f(a int) int { /* why */ return a /* that */ + 1 }\n"
	want := "package p\nfunc f(a int) int { return a + 1 }\n"
	min, table, err := p.Minify([]byte(src), nil, keepLines)
	if err != nil {
		t.Fatal(err)
	}
	if string(min) != want {
		t.Errorf("copy:\n%s\nwant:\n%s", min, want)
	}
	if back, err := p.Restore(min, table); err != nil || string(back) != src {
		t.Errorf("restore: %v\n%s", err, back)
	}
}

func TestKeepLinesKeepsDirectivesWhereTheyStand(t *testing.T) {
	src := `//go:build linux

// Package p.
package p

import "fmt"

func ExampleF() {
	fmt.Println("hi")

	// Output:
	// hi
}

//go:noinline
func g() {}
`
	want := `//go:build linux

package p
import "fmt"
func ExampleF() {
	fmt.Println("hi")
	// Output:
	// hi
}
//go:noinline
func g() {}
`
	min, table, err := p.Minify([]byte(src), nil, keepLines)
	if err != nil {
		t.Fatal(err)
	}
	if string(min) != want {
		t.Errorf("copy:\n%s\nwant:\n%s", min, want)
	}
	if back, err := p.Restore(min, table); err != nil || string(back) != src {
		t.Errorf("restore: %v\n%s", err, back)
	}
}

// An edit of a copy that keeps the source's lines reaches the original as
// an edit of a compact copy does: the comments stay, and what was typed is
// laid out as gofmt lays it out.
func TestMergeFromACopyThatKeepsLines(t *testing.T) {
	min, table, err := p.Minify([]byte(linesSrc), nil, keepLines)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(min), "\tfmt.Println(a, b)\n", "\tfmt.Println(b, a)\n\tif b == \"\" {\n\t\treturn os.ErrNotExist\n\t}\n", 1)
	if edited == string(min) {
		t.Fatal("the copy does not hold the line to edit")
	}
	got, err := p.Merge([]byte(linesSrc), []byte(edited), table)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(linesSrc, "\tfmt.Println(a, b) // twice\n", "\tfmt.Println(b, a) // twice\n\tif b == \"\" {\n\t\treturn os.ErrNotExist\n\t}\n", 1)
	if string(got) != want {
		t.Errorf("merged:\n%s\nwant:\n%s", got, want)
	}
}

// A long line of the source is still broken after a comma: a line that a
// Read cuts short is of no use.
func TestKeepLinesBreaksAVeryLongLine(t *testing.T) {
	src := "package p\n\nvar v = []int{" + strings.Repeat("1000000, ", 60) + "1}\n"
	min, table, err := p.Minify([]byte(src), nil, keepLines)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(min), "\n") {
		if len(line) > wrap+20 {
			t.Errorf("a line of %d bytes", len(line))
		}
	}
	if back, err := p.Restore(min, table); err != nil || string(back) != src {
		t.Errorf("restore: %v", err)
	}
}

func TestOutlineOfACopyThatKeepsLines(t *testing.T) {
	min, _, err := p.Minify([]byte(linesSrc), nil, keepLines)
	if err != nil {
		t.Fatal(err)
	}
	decls, err := p.Outline(min)
	if err != nil {
		t.Fatal(err)
	}
	var heads []string
	for _, d := range decls {
		heads = append(heads, d.Head)
	}
	got := strings.Join(heads, "|")
	want := "package p|import (…)|type T struct {…}|func F(a int, b string) error"
	if got != want {
		t.Errorf("heads: %s\nwant:  %s", got, want)
	}
	if last := decls[len(decls)-1]; last.First != 10 || last.Last != 17 {
		t.Errorf("F is on lines %d..%d, want 10..17", last.First, last.Last)
	}
}
