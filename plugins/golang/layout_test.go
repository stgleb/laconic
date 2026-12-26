package golang

import (
	"bytes"
	"go/format"
	"math/rand"
	"regexp"
	"strings"
	"testing"

	"github.com/stgleb/laconic/plugin"
)

// laidBase is laid out as gofmt lays a file out, but for one comment: gofmt
// has put a space after the slashes of such a comment since Go 1.19. A file
// last formatted before that is no longer what gofmt leaves, and that is
// enough for it not to be formatted as a whole after an edit.
const laidBase = `package p

import "fmt"

//sum(a, b) adds.
func sum(a, b int) int {
	if a == 0 {
		return b
	}
	return a + b // both
}

// twice doubles.
func twice(a int) int {
	fmt.Println(a)
	return 2 * a
}
`

// gofmt returns src as gofmt leaves it.
func gofmt(t *testing.T, src string) string {
	t.Helper()
	out, err := format.Source([]byte(src))
	if err != nil {
		t.Fatalf("gofmt of %q: %v", src, err)
	}
	return string(out)
}

// In a file that gofmt would change somewhere, an edit is laid out as gofmt
// lays it out all the same, and every line the edit does not reach stays as
// it is: the comment gofmt would change, and the line after the edit, which
// used to lose its indentation.
func TestMergeLaysAnEditOutInAFileGofmtWouldChange(t *testing.T) {
	const odd, clean = "//sum(a, b) adds.", "// sum(a, b) adds."
	formatted := strings.Replace(laidBase, odd, clean, 1)
	if gofmt(t, laidBase) != formatted {
		t.Fatalf("gofmt makes %q of the base: the test needs a file that differs from that in one comment", gofmt(t, laidBase))
	}
	min, _ := minify(t, laidBase)
	edit := func(old, new string) string {
		t.Helper()
		if strings.Count(min, old) != 1 {
			t.Fatalf("%q occurs %d times in %q", old, strings.Count(min, old), min)
		}
		return strings.Replace(min, old, new, 1)
	}
	cases := []struct{ name, edited, old, new string }{
		{"no edit", min, "", ""},
		{"statements at the start of a function", edit("func sum(a,b int)int{\n", "func sum(a,b int)int{\nn:=0\nfor i:=0;i<3;i++{\nn+=i}\n_=n\n"),
			"func sum(a, b int) int {\n", "func sum(a, b int) int {\n\tn := 0\n\tfor i := 0; i < 3; i++ {\n\t\tn += i\n\t}\n\t_ = n\n"},
		{"the same, typed with semicolons", edit("func sum(a,b int)int{\n", "func sum(a,b int)int{n:=0;for i:=0;i<3;i++{n+=i};_=n;"),
			"func sum(a, b int) int {\n", "func sum(a, b int) int {\n\tn := 0\n\tfor i := 0; i < 3; i++ {\n\t\tn += i\n\t}\n\t_ = n\n"},
		{"a value", edit("return 2*a", "return 3*a"),
			"\treturn 2 * a\n", "\treturn 3 * a\n"},
		{"a block around a line that stays", edit("fmt.Println(a)\n", "if a>0{\nfmt.Println(a)}\n"),
			"\tfmt.Println(a)\n", "\tif a > 0 {\n\t\tfmt.Println(a)\n\t}\n"},
		{"a statement taken out", edit("if a==0{\nreturn b}\n", ""),
			"\tif a == 0 {\n\t\treturn b\n\t}\n", ""},
		{"a line changed, its comment stays", edit("return a+b", "return a+b+1"),
			"\treturn a + b // both\n", "\treturn a + b + 1 // both\n"},
		{"a function between two", edit("func twice(", "func neg(a int)int{\nreturn -a}\nfunc twice("),
			"// twice doubles.\n", "func neg(a int) int {\n\treturn -a\n}\n\n// twice doubles.\n"},
		{"a function at the end", edit("return 2*a}\n", "return 2*a}\nfunc last(){}\n"),
			"\treturn 2 * a\n}\n", "\treturn 2 * a\n}\n\nfunc last() {}\n"},
		// Without a text to expect: the formatted file says what it is.
		{"an import and a variable", edit(`import"fmt"`, "import(\"fmt\"\n\"os\")\nvar _=os.Args"), "", ""},
		{"a type with fields and comments", edit("func twice(", "type pt struct{\nx int // across\nyy int // up\n}\nfunc twice("), "", ""},
	}
	for _, c := range cases {
		got, err := p.Merge([]byte(laidBase), []byte(c.edited), nil)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if c.old != "" || c.edited == min {
			want := laidBase
			if c.old != "" {
				if strings.Count(laidBase, c.old) != 1 {
					t.Fatalf("%s: %q not unique in base", c.name, c.old)
				}
				want = strings.Replace(laidBase, c.old, c.new, 1)
			}
			if string(got) != want {
				t.Errorf("%s:\n--- got\n%s--- want\n%s", c.name, got, want)
			}
		}
		// The same edit of the same file as gofmt leaves it: but for
		// the one comment, the two results are the same text.
		inClean, err := p.Merge([]byte(formatted), []byte(c.edited), nil)
		if err != nil || strings.Replace(string(inClean), clean, odd, 1) != string(got) {
			t.Errorf("%s: not what the edit makes of the formatted file (%v):\n--- got\n%s--- in the formatted file\n%s", c.name, err, got, inClean)
		}
	}
}

// Where gofmt would join lines, split one or drop one, the lines of the file
// and of what gofmt makes of it do not stand one for one. An edit next to
// such a place still lands where it belongs, and the place is left alone;
// an edit of such a line gets gofmt's layout for that line.
func TestMergeNextToLinesGofmtWouldChange(t *testing.T) {
	base := "package p\n\n\n" + // a blank line too many
		"func a() int {\n" +
		"\tx := 1  +  2\n" + // spaces too many
		"\tif x > 2 { return x }\n" + // a block gofmt gives three lines
		"\treturn 0\n" +
		"}   \n" + // spaces at the end
		"\n\n\n" + // blank lines too many
		"func b() int {\n" +
		"\treturn 1\n" +
		"}" // and no line break at the end
	if gofmt(t, base) == base {
		t.Fatal("gofmt leaves the base alone")
	}
	min, _ := minify(t, base)
	edit := func(old, new string) string {
		t.Helper()
		if strings.Count(min, old) != 1 {
			t.Fatalf("%q occurs %d times in %q", old, strings.Count(min, old), min)
		}
		return strings.Replace(min, old, new, 1)
	}
	cases := []struct{ name, edited, old, new string }{
		{"no edit", min, "", ""},
		{"after a block gofmt would split", edit("if x>2{return x}\n", "if x>2{return x}\nx++\n"),
			"\tif x > 2 { return x }\n", "\tif x > 2 { return x }\n\tx++\n"},
		{"before it", edit("if x>2{return x}\n", "x++\nif x>2{return x}\n"),
			"\tif x > 2 { return x }\n", "\tx++\n\tif x > 2 { return x }\n"},
		{"in a line gofmt would change", edit("x:=1+2", "x:=1+3"),
			"\tx := 1  +  2\n", "\tx := 1 + 3\n"},
		{"in the block gofmt would split", edit("if x>2{return x}", "if x>2{return x+1}"),
			"\tif x > 2 { return x }\n", "\tif x > 2 {\n\t\treturn x + 1\n\t}\n"},
		{"at the end of a function that ends oddly", edit("return 0}", "x--\nreturn 0}"),
			"\treturn 0\n", "\tx--\n\treturn 0\n"},
		{"in the last line but one", edit("return 1}", "return 2}"),
			"\treturn 1\n", "\treturn 2\n"},
	}
	for _, c := range cases {
		want := base
		if c.old != "" {
			if strings.Count(base, c.old) != 1 {
				t.Fatalf("%s: %q not unique in base", c.name, c.old)
			}
			want = strings.Replace(base, c.old, c.new, 1)
		}
		got, err := p.Merge([]byte(base), []byte(c.edited), nil)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		} else if string(got) != want {
			t.Errorf("%s:\n--- got\n%q\n--- want\n%q", c.name, got, want)
		}
	}

	// New declarations between blank lines too many, and after a last
	// line that does not end: where they go among the blank lines is
	// open, but every line of the file is still there, and gofmt makes
	// of the result what it makes of the edit in a formatted file.
	for name, edited := range map[string]string{
		"a function between two": edit("func b()int{", "func c(){}\nfunc b()int{"),
		"a function at the end":  edit("return 1}", "return 1}\nfunc c(){}"),
	} {
		got, err := p.Merge([]byte(base), []byte(edited), nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		rest := strings.Split(string(got), "\n")
		for _, line := range strings.Split(base, "\n") {
			at := 0
			for at < len(rest) && rest[at] != line {
				at++
			}
			if at == len(rest) {
				t.Errorf("%s: the line %q of the file is gone, or not where it was:\n%q", name, line, got)
				break
			}
			rest = rest[at+1:]
		}
		if !strings.Contains(string(got), "\nfunc c() {}") {
			t.Errorf("%s: the new function is not laid out:\n%q", name, got)
		}
		inClean, err := p.Merge([]byte(gofmt(t, base)), []byte(edited), nil)
		if err != nil || gofmt(t, string(got)) != string(inClean) {
			t.Errorf("%s: gofmt makes %q of the result, and the edit makes %q of the formatted file (%v)", name, gofmt(t, string(got)), inClean, err)
		}
	}
}

// A build line as it was written before Go 1.17: gofmt puts a //go:build
// line above it, so the file is not as gofmt leaves it. An edit does not
// bring that line in, and is laid out all the same.
func TestMergeLeavesAnOldBuildLineAlone(t *testing.T) {
	base := "// +build linux\n\npackage p\n\nfunc a() int {\n\treturn 1\n}\n"
	if want := "//go:build linux\n" + base; gofmt(t, base) != want {
		t.Fatalf("gofmt makes %q of the base, not %q", gofmt(t, base), want)
	}
	min, _ := minify(t, base)
	for old, new := range map[string]string{
		"return 1}\n":       "x:=1\nif x>0{\nx--}\nreturn 1}\n",
		"func a()int{":      "var v=2\nfunc a()int{",
		"// +build linux\n": "// +build linux darwin\n",
	} {
		if strings.Count(min, old) != 1 {
			t.Fatalf("%q occurs %d times in %q", old, strings.Count(min, old), min)
		}
		got, err := p.Merge([]byte(base), []byte(strings.Replace(min, old, new, 1)), nil)
		if err != nil {
			t.Errorf("%q for %q: %v", new, old, err)
			continue
		}
		want := map[string]string{
			"return 1}\n":       strings.Replace(base, "\treturn 1\n", "\tx := 1\n\tif x > 0 {\n\t\tx--\n\t}\n\treturn 1\n", 1),
			"func a()int{":      strings.Replace(base, "func a() int {", "var v = 2\n\nfunc a() int {", 1),
			"// +build linux\n": "//go:build linux || darwin\n" + strings.Replace(base, "linux\n", "linux darwin\n", 1),
		}[old]
		if string(got) != want {
			t.Errorf("%q for %q:\n--- got\n%s--- want\n%s", new, old, got, want)
		}
	}
}

// funcHead matches the first line of a function in a copy.
var funcHead = regexp.MustCompile(`(?m)^func[ (][^\n]*\{\n`)

// oddEdits makes the spacing of a file odd, edits it through its copy, and
// checks the edit against the same edit of the file as gofmt leaves it:
// gofmt must make the one result of the other, and the edit may take no
// line of the odd file that it does not take of the formatted one. It is
// part of the run over the standard library, in TestStdlib.
func oddEdits(t *testing.T, path string, src []byte) {
	clean, err := format.Source(src)
	if err != nil {
		return
	}
	// Spaces at the end of every third line, and every blank line twice.
	var b strings.Builder
	for i, line := range strings.SplitAfter(string(clean), "\n") {
		switch {
		case line == "\n":
			b.WriteString("\n\n")
		case i%3 == 0 && strings.HasSuffix(line, "\n"):
			b.WriteString(line[:len(line)-1] + "  \n")
		default:
			b.WriteString(line)
		}
	}
	odd := []byte(b.String())
	// In a string or a comment such spacing is not gofmt's to take out.
	if f, err := format.Source(odd); err != nil || !bytes.Equal(f, clean) {
		return
	}
	min, _, err := p.Minify(clean, nil, plugin.Options{})
	if again, _, err2 := p.Minify(odd, nil, plugin.Options{}); err != nil || err2 != nil || !bytes.Equal(again, min) {
		return
	}
	gone := func(from, to []byte) int {
		n := 0
		pairs, _ := pair(splitLines(from), splitLines(to), len(from))
		for _, j := range pairs {
			if j < 0 {
				n++
			}
		}
		return n
	}
	edits := []string{string(min) + "func laconicNew(a int)int{\nif a>0{\nreturn a}\nreturn -a}\n"}
	if at := funcHead.FindIndex(min); at != nil {
		edits = append(edits, string(min[:at[1]])+"laconicA:=0\nfor laconicI:=0;laconicI<3;laconicI++{\nlaconicA+=laconicI}\n_=laconicA\n"+string(min[at[1]:]))
	}
	for _, edited := range edits {
		want, err := p.Merge(clean, []byte(edited), nil)
		if err != nil {
			continue
		}
		got, err := p.Merge(odd, []byte(edited), nil)
		if err != nil {
			t.Errorf("%s: an edit of the file with odd spacing: %v", path, err)
			continue
		}
		if f, err := format.Source(got); err != nil || !bytes.Equal(f, want) {
			t.Errorf("%s: gofmt does not make the edit of the formatted file of the edit of the file with odd spacing (%v)", path, err)
		}
		if a, b := gone(odd, got), gone(clean, want); a != b {
			t.Errorf("%s: the edit takes %d lines of the file with odd spacing, and %d of the formatted file", path, a, b)
		}
	}
}

// laid does not trust its own lining up of lines: it has gofmt read the
// result. Merge always hands it what gofmt makes of the file; here it gets
// a text that only looks like that, with a string that has lost a space, and
// the line of the file is taken for the line of that text. The result would
// keep the space, which is not what the edit says, and is turned down.
func TestLaidChecksItsResult(t *testing.T) {
	orig := "package p\n\nvar s  =  \"a b\"\n"
	typed := "package p\n\nvar s  =  \"a b\"\nvar n=1\n"
	if out, ok := laid([]byte(orig), []byte(gofmt(t, orig)), []byte(typed)); !ok || string(out) != "package p\n\nvar s  =  \"a b\"\nvar n = 1\n" {
		t.Fatalf("laid = %q, %v", out, ok)
	}
	wrong := "package p\n\nvar s = \"ab\"\n"
	if out, ok := laid([]byte(orig), []byte(wrong), []byte(wrong+"var n=1\n")); ok {
		t.Errorf("laid took %q for the edit of a file that it is not the edit of", out)
	}
}

// pair must find as many lines that stay as there can be: the length of the
// longest common subsequence, in order, each line paired with an equal one.
func TestPair(t *testing.T) {
	lcs := func(a, b []string) int {
		row := make([]int, len(b)+1)
		for i := range a {
			prev := 0
			for j := range b {
				old := row[j+1]
				if a[i] == b[j] {
					row[j+1] = prev + 1
				} else if row[j] > row[j+1] {
					row[j+1] = row[j]
				}
				prev = old
			}
		}
		return row[len(b)]
	}
	rng := rand.New(rand.NewSource(7))
	lines := func(n, kinds int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = string(rune('a' + rng.Intn(kinds)))
		}
		return out
	}
	for round := 0; round < 2000; round++ {
		a, b := lines(rng.Intn(14), 1+rng.Intn(4)), lines(rng.Intn(14), 1+rng.Intn(4))
		to, ok := pair(a, b, 1000)
		if !ok || len(to) != len(a) {
			t.Fatalf("pair(%q, %q) = %v, %v", a, b, to, ok)
		}
		n, last := 0, -1
		for i, j := range to {
			if j < 0 {
				continue
			}
			if j <= last || j >= len(b) || a[i] != b[j] {
				t.Fatalf("pair(%q, %q) = %v: line %d is paired with %d", a, b, to, i, j)
			}
			n, last = n+1, j
		}
		if want := lcs(a, b); n != want {
			t.Fatalf("pair(%q, %q) = %v: %d lines stay, %d can", a, b, to, n, want)
		}
	}
	// Lists that differ in more lines than the limit are given up on.
	far, other := []string{"a", "b", "c", "d"}, []string{"w", "x", "y", "z"}
	if _, ok := pair(far, other, 7); ok {
		t.Error("pair went on past its limit")
	}
	if to, ok := pair(far, other, 8); !ok || len(to) != 4 || to[0] != -1 || to[3] != -1 {
		t.Errorf("pair of lists with nothing in common = %v, %v", to, ok)
	}
	if to, ok := pair(nil, []string{"a"}, 10); !ok || len(to) != 0 {
		t.Errorf("pair(nil, [a]) = %v, %v", to, ok)
	}
}
