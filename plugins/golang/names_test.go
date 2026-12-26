package golang

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stgleb/laconic/plugin"
)

// shorten minifies src with short names on and checks the exact restore.
func shorten(t *testing.T, src string, prev []byte) (string, []byte) {
	t.Helper()
	min, table, err := p.Minify([]byte(src), prev, plugin.Options{ShortNames: true})
	if err != nil {
		t.Fatalf("Minify(%q): %v", src, err)
	}
	back, err := p.Restore(min, table)
	if err != nil || string(back) != src {
		t.Fatalf("Restore(%q) = %q, %v", min, back, err)
	}
	return string(min), table
}

const sumBase = `package p

func sum(values []int) int {
	total := 0
	for _, value := range values {
		total += value
	}
	if total > 100 {
		total = 100
	}
	return total + len(values)
}
`

func TestShortNames(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"only a name that pays for its table entry",
			sumBase,
			"//laconic:names a=total\npackage p\nfunc sum(values[]int)int{\na:=0\nfor _,value:=range values{\na+=value}\nif a>100{\na=100}\nreturn a+len(values)}\n"},
		{"most used first, exported names in capitals",
			"package p\n\ntype Config struct{ Name string }\n\nfunc Load(c Config) Config {\n\tc.Name = c.Name + c.Name + c.Name\n\treturn Config{Name: c.Name}\n}\n",
			"//laconic:names A=Name B=Config\npackage p\ntype B struct{A string}\nfunc Load(c B)B{\nc.A=c.A+c.A+c.A\nreturn B{A:c.A}}\n"},
		{"built-ins, the package name, imports and names from elsewhere stay",
			"package strs\n\nimport (\n\t\"strings\"\n\tstr \"strconv\"\n)\n\nfunc join(parts []string) string {\n\tstrs := strings.Join(parts, \",\") + strings.Join(parts, \";\") + strings.Join(parts, \"|\") + strings.Join(parts, \"/\")\n\treturn strs + str.Itoa(len(parts)) + str.Itoa(len(parts)) + str.Itoa(len(parts)) + str.Itoa(len(parts))\n}\n",
			"//laconic:names a=parts\npackage strs\nimport(\"strings\"\nstr\"strconv\")\nfunc join(a[]string)string{\nstrs:=strings.Join(a,\",\")+strings.Join(a,\";\")+strings.Join(a,\"|\")+strings.Join(a,\"/\")\nreturn strs+str.Itoa(len(a))+str.Itoa(len(a))+str.Itoa(len(a))+str.Itoa(len(a))}\n"},
		{"a short form is never a name the file already uses",
			"package p\n\nfunc f(a, b int) int {\n\tresult := a + b\n\tresult = result * result * result\n\treturn result + result\n}\n",
			"//laconic:names c=result\npackage p\nfunc f(a,b int)int{\nc:=a+b\nc=c*c*c\nreturn c+c}\n"},
		{"the line goes above a build constraint",
			"//go:build linux\n\npackage p\n\nfunc f() int {\n\tresult := 1\n\tresult = result * result * result\n\treturn result + result\n}\n",
			"//laconic:names a=result\n//go:build linux\n\npackage p\nfunc f()int{\na:=1\na=a*a*a\nreturn a+a}\n"},
		{"nothing to shorten, no line",
			"package p\n\nfunc f() int { return 1 }\n",
			"package p\nfunc f()int{return 1}\n"},
	}
	for _, c := range cases {
		if got, _ := shorten(t, c.src, nil); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}

	// The setting is off unless asked for.
	if got, _ := minify(t, sumBase); strings.Contains(got, "laconic:names") || !strings.Contains(got, "total") {
		t.Errorf("names shortened without the setting: %q", got)
	}

	// A file that does not parse has no declarations to go by.
	broken := "package p\n\nfunc f() int {\n\tresult := 1\n\tresult = result * result * result )\n\treturn result + result\n}\n"
	plain, _ := minify(t, broken)
	if got, _ := shorten(t, broken, nil); got != plain {
		t.Errorf("unparsable file:\n got %q\nwant %q", got, plain)
	}
}

func TestShortNamesAreKept(t *testing.T) {
	_, first := shorten(t, sumBase, nil)

	// values is now used more than total, which keeps the letter it had.
	more := strings.Replace(sumBase, "len(values)", "len(values) + len(values) + len(values) + len(values) + len(values) + len(values)", 1)
	const tail = "+len(%[1]s)+len(%[1]s)+len(%[1]s)+len(%[1]s)+len(%[1]s)+len(%[1]s)}\n"
	kept := "//laconic:names a=total b=values\npackage p\nfunc sum(b[]int)int{\na:=0\nfor _,value:=range b{\na+=value}\nif a>100{\na=100}\nreturn a" + strings.ReplaceAll(tail, "%[1]s", "b")
	got, second := shorten(t, more, first)
	if got != kept {
		t.Errorf("with the earlier table:\n got %q\nwant %q", got, kept)
	}
	fresh := "//laconic:names a=values b=total\npackage p\nfunc sum(a[]int)int{\nb:=0\nfor _,value:=range a{\nb+=value}\nif b>100{\nb=100}\nreturn b" + strings.ReplaceAll(tail, "%[1]s", "a")
	if got, _ := shorten(t, more, nil); got != fresh {
		t.Errorf("without it:\n got %q\nwant %q", got, fresh)
	}

	// A name that left the file keeps its short form to itself.
	gone := "package p\n\nfunc sum(values []int) int {\n\treturn len(values) + len(values) + len(values) + len(values) + len(values) + len(values)\n}\n"
	got, third := shorten(t, gone, second)
	if want := "//laconic:names b=values\npackage p\nfunc sum(b[]int)int{\nreturn len(b)+len(b)+len(b)+len(b)+len(b)+len(b)}\n"; got != want {
		t.Errorf("after total left:\n got %q\nwant %q", got, want)
	}
	names, err := plugin.TableNames(third)
	if want := []plugin.Name{{Short: "a", Long: "total"}, {Short: "b", Long: "values"}}; err != nil || !reflect.DeepEqual(names, want) {
		t.Errorf("recorded names = %v, %v, want %v", names, err, want)
	}

	// A new real name that is somebody's short form gets one of its own.
	clash := strings.NewReplacer("value := range", "a := range", "+= value", "+= a").Replace(sumBase)
	got, _ = shorten(t, clash, first)
	if want := "//laconic:names a=total b=a\npackage p\nfunc sum(values[]int)int{\na:=0\nfor _,b:=range values{\na+=b}\nif a>100{\na=100}\nreturn a+len(values)}\n"; got != want {
		t.Errorf("clash:\n got %q\nwant %q", got, want)
	}
	if got, _ := shorten(t, clash, nil); !strings.HasPrefix(got, "//laconic:names b=total\n") {
		t.Errorf("clash without an earlier table: %q", got)
	}
}

func TestShortForm(t *testing.T) {
	for i, want := range map[int]string{0: "a", 25: "z", 26: "aa", 26 + 35: "a9", 26 + 36: "ba", 26 + 26*36 - 1: "z9", 26 + 26*36: "aaa", shortForms - 1: "z99"} {
		if got := shortForm(i, false); got != want {
			t.Errorf("shortForm(%d) = %q, want %q", i, got, want)
		}
	}
	if got := shortForm(27, true); got != "Ab" {
		t.Errorf("shortForm(27, true) = %q", got)
	}
}

const namedBase = `// Package p counts.
package p

// limit caps a total.
const limit = 100

// addAll adds values up.
func addAll(values []int) int {
	total := 0 // running
	for _, value := range values {
		total += value
	}
	// cap it
	if total > limit {
		total = limit
	}
	return total + len(values) // done
}

// thrice is addAll three times.
func thrice(values []int) int {
	return addAll(values) + addAll(values) + addAll(values)
}
`

func TestMergeShortNames(t *testing.T) {
	min, table := shorten(t, namedBase, nil)
	const line = "//laconic:names a=values b=total c=addAll\n"
	if want := line + "package p\nconst limit=100\nfunc c(a[]int)int{\nb:=0\nfor _,value:=range a{\nb+=value}\nif b>limit{\nb=limit}\nreturn b+len(a)}\nfunc thrice(a[]int)int{\nreturn c(a)+c(a)+c(a)}\n"; min != want {
		t.Fatalf("copy:\n got %q\nwant %q", min, want)
	}
	edit := func(old, new string) string {
		t.Helper()
		if strings.Count(min, old) != 1 {
			t.Fatalf("%q occurs %d times in %q", old, strings.Count(min, old), min)
		}
		return strings.Replace(min, old, new, 1)
	}
	const calls = "return c(a)+c(a)+c(a)"
	lower := edit("b=limit", "b=limit-1")
	cases := []struct{ name, edited, old, new string }{
		{"no edit", min, "", ""},
		{"through a short form", lower, "total = limit\n", "total = limit - 1\n"},
		{"short forms and a name in full, side by side", edit("b:=0\n", "b:=0\nb+=len(a)\ntotal++\n"),
			"\ttotal := 0 // running\n", "\ttotal := 0 // running\n\ttotal += len(values)\n\ttotal++\n"},
		{"a new function with a name of its own", edit(calls+"}", calls+"}\n\nfunc twice(a []int) int {\n\tn := c(a)\n\treturn n * 2\n}"),
			"addAll(values)\n}\n", "addAll(values)\n}\n\nfunc twice(values []int) int {\n\tn := addAll(values)\n\treturn n * 2\n}\n"},
		{"another variable of a name that is one already", edit(calls, "b := c(a)\n\treturn b * 3\n"),
			"\treturn addAll(values) + addAll(values) + addAll(values)\n", "\ttotal := addAll(values)\n\treturn total * 3\n"},
		{"the names line deleted", strings.TrimPrefix(lower, line), "total = limit\n", "total = limit - 1\n"},
		{"the names line changed", strings.Replace(lower, line, "//laconic:names a=wrong b=worse\n", 1), "total = limit\n", "total = limit - 1\n"},
	}
	for _, c := range cases {
		want := namedBase
		if c.old != "" {
			if strings.Count(namedBase, c.old) != 1 {
				t.Fatalf("%s: %q not unique in base", c.name, c.old)
			}
			want = strings.Replace(namedBase, c.old, c.new, 1)
		}
		got, err := p.Merge([]byte(namedBase), []byte(c.edited), table)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		} else if string(got) != want {
			t.Errorf("%s:\n--- got\n%s--- want\n%s", c.name, got, want)
		}
	}

	// A taken name cannot be declared as something it is not already.
	for name, edited := range map[string]string{
		"a variable named like a function":  edit(calls, "for c:=0;c<2;c++{};return 0"),
		"a second function of the name":     edit(calls+"}", calls+"};func c()int{return 1}"),
		"a field named like a variable":     edit(calls+"}", calls+"};type T struct{b int}"),
		"the same, with the name in full":   edit(calls+"}", calls+"};type T struct{total int}"),
		"a function named like a parameter": edit(calls+"}", calls+"};func values()int{return 1}"),
	} {
		got, err := p.Merge([]byte(namedBase), []byte(edited), table)
		if err == nil {
			t.Errorf("%s: merged as\n%s", name, got)
		} else if msg := err.Error(); !strings.Contains(msg, "addAll") && !strings.Contains(msg, "total") && !strings.Contains(msg, "values") {
			t.Errorf("%s: error does not name the conflict: %v", name, err)
		}
	}
}
