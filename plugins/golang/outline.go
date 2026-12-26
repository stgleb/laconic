package golang

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"unicode/utf8"

	"github.com/stgleb/laconic/plugin"
)

const (
	// longFunc is the number of lines above which a function gets the
	// cases of its switches listed. An interpreter's loop or a parser's
	// switch runs to hundreds of lines, and one entry for it tells an
	// agent nothing about where to read.
	longFunc = 60
	// caseLines is the least a case spans to be listed. A shorter one is
	// found as soon by reading the lines around it.
	caseLines = 3
	// headMax is the longest heading, in bytes.
	headMax = 150
)

// Outline lists the declarations of a copy: the package clause, every
// declaration of the file, and the cases of the switches of long functions.
func (Plugin) Outline(min []byte) ([]plugin.Decl, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", min, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("outline: %w", err)
	}
	// A place is where it is in the copy: a //line comment, which a copy
	// keeps, would have it counted from another number.
	at := func(p token.Pos) token.Position { return fset.PositionFor(p, false) }
	line := func(p token.Pos) int { return at(p).Line }
	// text is the source between two places, on one line.
	text := func(from, to token.Pos) string {
		return short(oneLine(string(min[at(from).Offset:at(to).Offset])))
	}
	lines := strings.Split(string(min), "\n")
	var out []plugin.Decl
	add := func(first, last int, head string, inner bool) {
		if first == last && !inner {
			head = short(lines[first-1])
		}
		out = append(out, plugin.Decl{First: first, Last: last, Head: strings.TrimSpace(head), Inner: inner})
	}
	add(line(f.Package), line(f.Package), "", false)

	// cases lists the cases of the switches among list, the statements of
	// a function's body, and of those in a loop there: a loop around a
	// switch is how such functions are written.
	var cases func(list []ast.Stmt, deep bool)
	cases = func(list []ast.Stmt, deep bool) {
		for _, s := range list {
			var body *ast.BlockStmt
			switch s := s.(type) {
			case *ast.SwitchStmt:
				body = s.Body
			case *ast.TypeSwitchStmt:
				body = s.Body
			case *ast.SelectStmt:
				body = s.Body
			case *ast.ForStmt:
				if !deep {
					cases(s.Body.List, true)
				}
			case *ast.RangeStmt:
				if !deep {
					cases(s.Body.List, true)
				}
			case *ast.LabeledStmt:
				cases([]ast.Stmt{s.Stmt}, deep)
			}
			if body == nil {
				continue
			}
			for _, c := range body.List {
				var colon token.Pos
				switch c := c.(type) {
				case *ast.CaseClause:
					colon = c.Colon
				case *ast.CommClause:
					colon = c.Colon
				}
				if first, last := line(c.Pos()), line(c.End()-1); last-first+1 >= caseLines {
					add(first, last, text(c.Pos(), colon+1), true)
				}
			}
		}
	}

	for _, d := range f.Decls {
		first, last := line(d.Pos()), line(d.End()-1)
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Body == nil {
				add(first, last, text(d.Pos(), d.End()), false)
				continue
			}
			add(first, last, text(d.Pos(), d.Body.Lbrace), false)
			if last-first+1 > longFunc {
				cases(d.Body.List, false)
			}
		case *ast.GenDecl:
			head := lines[first-1]
			switch {
			case d.Lparen.IsValid():
				head = text(d.Pos(), d.Lparen) + "(…)"
			case d.Tok == token.TYPE && len(d.Specs) == 1:
				switch t := d.Specs[0].(*ast.TypeSpec).Type.(type) {
				case *ast.StructType:
					head = text(d.Pos(), t.Fields.Opening) + "{…}"
				case *ast.InterfaceType:
					head = text(d.Pos(), t.Methods.Opening) + "{…}"
				}
			}
			add(first, last, head, false)
		}
	}
	return out, nil
}

// oneLine joins the lines of a heading. A line that is indented, as a copy
// that keeps the source's lines has them, is set off by a space.
func oneLine(s string) string {
	parts := strings.Split(s, "\n")
	for i, part := range parts[1:] {
		if trimmed := strings.TrimLeft(part, " \t"); len(trimmed) < len(part) {
			parts[i+1] = " " + trimmed
		}
	}
	return strings.Join(parts, "")
}

// short cuts a heading that is too long, at the end of a character.
func short(s string) string {
	if len(s) <= headMax {
		return s
	}
	cut := headMax
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
