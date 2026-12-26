package golang

import (
	"regexp"
	"testing"

	"github.com/stgleb/laconic/plugin"
)

func TestSearchPattern(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`F`, `F`},
		{`func \(d \*Decoder\) decodeMap`, `func ?\(d ?\*Decoder\) ?decodeMap`},
		{`case "in"`, `case ?"in"`},
		{`x := y`, `x ?:= ?y`},
		{`a\ b`, `a ?b`},
		{"a\tb", "a\t?b"},
		{`a\tb`, `a\t?b`},
		// As many as there are becomes as many as there may be.
		{`^\s+return`, `^\s*return`},
		{`a +b`, `a *b`},
		{`a\t+?b`, `a\t*?b`},
		// What is optional or counted already stays as written.
		{`a\s*b`, `a\s*b`},
		{`a *b`, `a *b`},
		{`a ?b`, `a ?b`},
		{`a {2}b`, `a {2}b`},
		// A class says what one character may be, and is left alone.
		{`[ \t]x y`, `[ \t]x ?y`},
		{`[^ ]+ x`, `[^ ]+ ?x`},
		{`[[:space:]] x`, `[[:space:]] ?x`},
		// A backslash that is itself escaped escapes nothing.
		{`a\\ b`, `a\\ ?b`},
		{`a\\s+b`, `a\\s+b`},
		// In a pattern that ignores its own spaces there is none to make optional.
		{`(?x) a b`, `(?x) a b`},
	} {
		if got := (Plugin{}).SearchPattern(c.in); got != c.want {
			t.Errorf("SearchPattern(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// What a pattern finds in a source file, the pattern made for copies finds
// in the copy of that file, and still finds in the file.
func TestSearchPatternFindsTheCodeInACopy(t *testing.T) {
	src := "package a\n\ntype D struct{}\n\nfunc (d *D) decodeMap(name string, n int) error {\n\tx := n + 1\n\tswitch name {\n\tcase \"in\":\n\t\treturn nil\n\t}\n\t_ = x\n\treturn nil\n}\n"
	min, _, err := Plugin{}.Minify([]byte(src), nil, plugin.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, pattern := range []string{
		`func \(d \*D\) decodeMap`, `case "in"`, `x := n \+ 1`, `name string, n int`, `\) error \{`, `^\s+return nil`, `^\t_ = x$`, `switch name`, `decodeMap`,
	} {
		if !regexp.MustCompile("(?m)" + pattern).MatchString(src) {
			t.Fatalf("%q does not match the source: the test is wrong", pattern)
		}
		loose := Plugin{}.SearchPattern(pattern)
		re, err := regexp.Compile("(?m)" + loose)
		if err != nil {
			t.Errorf("%q became %q: %v", pattern, loose, err)
			continue
		}
		if !re.Match(min) {
			t.Errorf("%q, as %q, finds nothing in the copy:\n%s", pattern, loose, min)
		}
		if !re.MatchString(src) {
			t.Errorf("%q, as %q, no longer matches the source", pattern, loose)
		}
	}
}
