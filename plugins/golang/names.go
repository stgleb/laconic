package golang

import (
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/stgleb/laconic/plugin"
)

// namesPrefix starts the first line of a copy that shows names in a short
// form. The line says what each short form stands for.
const namesPrefix = "//laconic:names"

// The places a name can be declared in.
const (
	atTop    = iota // function, type, variable or constant of the package
	asMember        // method, struct field or interface method
	inFunc          // parameter, result, receiver, type parameter, label, local
)

// decls counts, for every name f declares, its declarations of each kind.
func decls(f *ast.File) map[string][3]int {
	d := map[string][3]int{}
	add := func(kind int, ids ...*ast.Ident) {
		for _, id := range ids {
			if id != nil && id.Name != "_" {
				c := d[id.Name]
				c[kind]++
				d[id.Name] = c
			}
		}
	}
	fields := func(kind int, list *ast.FieldList) {
		if list != nil {
			for _, f := range list.List {
				add(kind, f.Names...)
			}
		}
	}
	specs := func(kind int, decl ast.Decl) {
		gen, _ := decl.(*ast.GenDecl)
		if gen == nil {
			return
		}
		for _, spec := range gen.Specs {
			switch spec := spec.(type) {
			case *ast.ValueSpec:
				add(kind, spec.Names...)
			case *ast.TypeSpec:
				add(kind, spec.Name)
				fields(inFunc, spec.TypeParams)
			}
		}
	}
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); !ok {
			specs(atTop, decl)
		} else if fn.Recv == nil {
			add(atTop, fn.Name)
		} else {
			add(asMember, fn.Name)
			fields(inFunc, fn.Recv)
		}
	}
	ident := func(e ast.Expr) {
		if id, ok := e.(*ast.Ident); ok {
			add(inFunc, id)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncType:
			fields(inFunc, n.TypeParams)
			fields(inFunc, n.Params)
			fields(inFunc, n.Results)
		case *ast.StructType:
			fields(asMember, n.Fields)
		case *ast.InterfaceType:
			fields(asMember, n.Methods)
		case *ast.DeclStmt:
			specs(inFunc, n.Decl)
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				for _, e := range n.Lhs {
					ident(e)
				}
			}
		case *ast.RangeStmt:
			if n.Tok == token.DEFINE {
				ident(n.Key)
				ident(n.Value)
			}
		case *ast.LabeledStmt:
			add(inFunc, n.Label)
		}
		return true
	})
	return d
}

// fixed returns the names f declares that are never shortened: its package
// name and the names of its imports. A package imported without a name is
// taken to be called as its path ends.
func fixed(f *ast.File) map[string]bool {
	m := map[string]bool{f.Name.Name: true}
	for _, spec := range f.Imports {
		if spec.Name != nil {
			m[spec.Name.Name] = true
			continue
		}
		p, _ := strconv.Unquote(spec.Path.Value)
		base := path.Base(p)
		if len(base) > 1 && base[0] == 'v' && strings.Trim(base[1:], "0123456789") == "" {
			base = path.Base(path.Dir(p)) // example.com/mod/v2
		}
		m[base] = true
	}
	return m
}

// shortForms is how many short forms shortForm knows for each case.
const shortForms = 26 + 26*36 + 26*36*36

// shortForm returns the i-th short form, the shortest first: a letter, then
// a letter followed by one or two letters or digits. Exported names get a
// capital first letter, so a copy still shows what a package exports.
func shortForm(i int, exported bool) string {
	const rest = "abcdefghijklmnopqrstuvwxyz0123456789"
	first := byte('a')
	if exported {
		first = 'A'
	}
	switch {
	case i < 26:
		return string(first + byte(i))
	case i < 26+26*36:
		i -= 26
		return string([]byte{first + byte(i/36), rest[i%36]})
	}
	i -= 26 + 26*36
	return string([]byte{first + byte(i/(36*36)), rest[i/36%36], rest[i%36]})
}

// pays reports whether writing long as short, uses times over, is worth the
// entry "short=long" it needs in the names line. The saving has to be twice
// the entry: counted in tokens rather than bytes, that did better than
// merely covering it.
func pays(uses int, long, short string) bool {
	return uses*(len(long)-len(short)) > 2*(len(long)+len(short)+2)
}

// names are the identifiers a copy shows in a short form.
type names struct {
	list  []plugin.Name     // every pair ever made for the file, oldest first
	short map[string]string // name to short form
	long  map[string]string // short form to name
	uses  map[string]int    // how often each identifier occurs in the file
}

func (n *names) bind(short, long string) {
	n.list = append(n.list, plugin.Name{Short: short, Long: long})
	n.short[long] = short
	n.long[short] = long
}

// assign decides which identifiers of a file its copy shows in a short form.
// kept are the tokens of the copy, f is the parsed file, or nil if it does
// not parse, and prev are the pairs of the copy being replaced.
//
// Every pair of prev stays as it is, also when its name has left the file:
// a short form never comes to mean something else. Of the other names, the
// ones the file declares are taken most used first, and each gets the
// shortest form that is free, if that pays.
func assign(kept []tok, f *ast.File, prev []plugin.Name) *names {
	n := &names{short: map[string]string{}, long: map[string]string{}, uses: map[string]int{}}
	for _, t := range kept {
		if t.kind == token.IDENT {
			n.uses[t.text]++
		}
	}
	for _, p := range prev {
		if p.Short != "" && p.Long != "" && n.short[p.Long] == "" && n.long[p.Short] == "" {
			n.bind(p.Short, p.Long)
		}
	}
	var next [2]int // where to look for the next free form, by case
	free := func(name string) string {
		exported := ast.IsExported(name)
		at := &next[0]
		if exported {
			at = &next[1]
		}
		for ; *at < shortForms; *at++ {
			s := shortForm(*at, exported)
			if n.uses[s] == 0 && n.long[s] == "" && n.short[s] == "" && !token.IsKeyword(s) && types.Universe.Lookup(s) == nil {
				return s
			}
		}
		return ""
	}

	// A name of the file that has become somebody's short form needs one of
	// its own, or the copy would not say which of the two is meant.
	var clash []string
	for name := range n.uses {
		if n.long[name] != "" && n.short[name] == "" {
			clash = append(clash, name)
		}
	}
	sort.Strings(clash)
	for _, name := range clash {
		if s := free(name); s != "" {
			n.bind(s, name)
		}
	}
	if f == nil {
		return n
	}

	never := fixed(f)
	var own []string
	for name := range decls(f) {
		if n.uses[name] > 0 && n.short[name] == "" && !never[name] && types.Universe.Lookup(name) == nil {
			own = append(own, name)
		}
	}
	sort.Slice(own, func(i, j int) bool {
		a, b := own[i], own[j]
		if n.uses[a] != n.uses[b] {
			return n.uses[a] > n.uses[b]
		}
		if len(a) != len(b) {
			return len(a) > len(b)
		}
		return a < b
	})
	for _, name := range own {
		if s := free(name); s != "" && pays(n.uses[name], name, s) {
			n.bind(s, name)
		}
	}
	return n
}

// written returns t as the copy spells it.
func (n *names) written(t tok) string {
	if n != nil && t.kind == token.IDENT {
		if s, ok := n.short[t.text]; ok {
			return s
		}
	}
	return t.text
}

// line returns the first line of the copy, which lists the short forms the
// copy uses and what they stand for, or "" if it uses none.
func (n *names) line() string {
	if n == nil {
		return ""
	}
	var shown []plugin.Name
	for _, p := range n.list {
		if n.uses[p.Long] > 0 {
			shown = append(shown, p)
		}
	}
	if len(shown) == 0 {
		return ""
	}
	sort.Slice(shown, func(i, j int) bool {
		a, b := shown[i].Short, shown[j].Short
		if len(a) != len(b) {
			return len(a) < len(b)
		}
		return a < b
	})
	var sb strings.Builder
	sb.WriteString(namesPrefix)
	for _, p := range shown {
		sb.WriteString(" " + p.Short + "=" + p.Long)
	}
	sb.WriteByte('\n')
	return sb.String()
}
