// Package golang is the laconic plugin for Go source files.
//
// Minify writes the file's tokens with as little between them as the scanner
// allows: no indentation and no comments. A statement has a line to itself,
// and the body of a block starts a line where it did in the source. Compiler
// directives are kept.
// Everything left out goes into a restore table, so the original comes back
// byte for byte.
package golang

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"regexp"
	"strings"

	"github.com/stgleb/laconic/plugin"
)

func init() { plugin.Register(Plugin{}) }

// Plugin implements plugin.Plugin for Go.
type Plugin struct{}

func (Plugin) Name() string { return "go" }

func (Plugin) Match(rel string) bool { return strings.HasSuffix(rel, ".go") }

// Patterns says the same as Match, to a tool that takes patterns.
func (Plugin) Patterns() []string { return []string{"*.go"} }

func (Plugin) Restore(min, table []byte) ([]byte, error) { return plugin.ApplyTable(min, table) }

// Format lays src out as gofmt does.
func (Plugin) Format(src []byte) ([]byte, error) { return format.Source(src) }

type tok struct {
	kind token.Token
	text string
	off  int
	semi bool // the scanner inserted a semicolon since the previous token
	own  bool // a directive that must keep a line to itself
}

func (t tok) end() int { return t.off + len(t.text) }

// scan tokenizes src, comments included, leaving out the semicolons the
// scanner inserts itself.
func scan(src []byte) ([]tok, error) {
	if bytes.IndexByte(src, '\r') >= 0 {
		return nil, errors.New("carriage returns are not supported")
	}
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var firstErr error
	var s scanner.Scanner
	s.Init(file, src, func(pos token.Position, msg string) {
		if firstErr == nil {
			firstErr = fmt.Errorf("line %d: %s", pos.Line, msg)
		}
	}, scanner.ScanComments)
	var toks []tok
	semi := false
	for {
		pos, kind, lit := s.Scan()
		if kind == token.EOF {
			break
		}
		if kind == token.SEMICOLON && lit != ";" {
			semi = true
			continue
		}
		text := lit
		if text == "" {
			text = kind.String()
		}
		t := tok{kind: kind, text: text, off: file.Offset(pos), semi: semi}
		if t.end() > len(src) || string(src[t.off:t.end()]) != text {
			return nil, errors.New("token text does not match the source")
		}
		toks = append(toks, t)
		semi = false
	}
	return toks, firstErr
}

// exampleOutput matches the comment that go test reads an example's expected
// output from.
var exampleOutput = regexp.MustCompile(`(?i)^/[/*]\s*(unordered )?output:`)

var lineDirectives = []string{"//go:", "//line ", "//export ", "//extern ", "// +build", "//+build"}

// keep returns the tokens of src that a minified copy holds: everything but
// comments, plus the comments that are directives.
//
// A directive is a //go:, //line, //export, //extern or +build comment that
// starts its line, a /*line comment, a comment directly above import "C" or
// above "C" in a group of imports, or the "Output:" comment of an example
// test.
func keep(src []byte, all []tok) []tok { return keepAlso(src, all, nil) }

// keepAlso is keep, and keeps the comments also says to as well.
func keepAlso(src []byte, all []tok, also func(tok) bool) []tok {
	own := make([]bool, len(all))
	inline := make([]bool, len(all))
	for i, t := range all {
		switch {
		case t.kind == token.IMPORT && i+1 < len(all) && (all[i+1].text == `"C"` || onlyC(all[i+1:])),
			t.text == `"C"` && i > 0 && all[i-1].kind != token.IMPORT:
			// The cgo preamble: comments right above, with no blank line.
			for k := i - 1; k >= 0 && all[k].kind == token.COMMENT && oneBreak(string(src[all[k].end():all[k+1].off])); k-- {
				own[k] = true
			}
		case t.kind != token.COMMENT:
		case exampleOutput.MatchString(t.text):
			// The expected output of an example test, to the end of
			// its comment group.
			for k := i; k < len(all) && all[k].kind == token.COMMENT; k++ {
				own[k] = true
			}
		case strings.HasPrefix(t.text, "/*line "):
			inline[i] = true
		case strings.HasPrefix(t.text, "//"):
			lineStart := bytes.LastIndexByte(src[:t.off], '\n') + 1
			if strings.TrimLeft(string(src[lineStart:t.off]), " \t") != "" {
				break
			}
			for _, d := range lineDirectives {
				if strings.HasPrefix(t.text, d) && (d != "//line " || t.off == lineStart) {
					own[i] = true
				}
			}
		}
	}
	kept := make([]tok, 0, len(all))
	semi := false
	for i, t := range all {
		semi = semi || t.semi
		if t.kind == token.COMMENT && !own[i] && !inline[i] && (also == nil || !also(t)) {
			continue
		}
		t.semi, t.own = semi, own[i]
		kept = append(kept, t)
		semi = false
	}
	return kept
}

// oneBreak reports whether gap, the text between two tokens, puts the
// second on the line after the first: one line break and indentation.
func oneBreak(gap string) bool {
	return strings.Count(gap, "\n") == 1 && strings.Trim(gap, " \t\n") == ""
}

// onlyC reports whether toks, the tokens after an import keyword, are a
// group holding "C" and nothing else. The cgo tool takes the comment above
// such a group for the preamble, as it does the one above import "C".
func onlyC(toks []tok) bool {
	var code []tok
	for _, t := range toks {
		if t.kind == token.COMMENT {
			continue
		}
		if code = append(code, t); len(code) == 3 {
			break
		}
	}
	return len(code) == 3 && code[0].kind == token.LPAREN && code[1].text == `"C"` && code[2].kind == token.RPAREN
}

// blankLine reports whether gap, the text between two tokens, holds an
// empty line.
func blankLine(gap []byte) bool {
	breaks := 0
	for _, c := range gap {
		switch c {
		case '\n':
			if breaks++; breaks == 2 {
				return true
			}
		case ' ', '\t':
		default:
			breaks = 0
		}
	}
	return false
}

// ownLine reports whether t must be alone on its line in minified text.
func ownLine(t tok) bool {
	return t.own || t.kind == token.COMMENT && strings.HasPrefix(t.text, "//")
}

// wrap is the length past which a line of minified text is broken off
// after the next comma. A long list of values has no statement end to break
// at, and a line that cannot be read in part or shown by a search is of no
// use to an agent.
const wrap = 160

func (Plugin) Minify(src, prev []byte, opt plugin.Options) (min, table []byte, err error) {
	all, err := scan(src)
	if err != nil {
		return nil, nil, err
	}
	kept := keep(src, all)
	file := parse(src)
	var short *names
	if opt.ShortNames {
		old, _ := plugin.TableNames(prev) // a table that cannot be read has no say
		short = assign(kept, file, old)
	}
	out := make([]byte, 0, len(src))
	var splices []plugin.Splice
	head := short.line()
	if head != "" {
		out = append(out, head...)
		splices = append(splices, plugin.Splice{Del: len(head)})
	}
	wrote := make([]tok, len(kept)) // the tokens as the copy spells them
	end := 0                        // offset in src just past the previous kept token
	line := 0                       // offset in out where its last line starts
	put := func(sep string, gap []byte) {
		if sep != string(gap) {
			splices = append(splices, plugin.Splice{Off: len(out), Del: len(sep), Ins: gap})
		}
		out = append(out, sep...)
	}
	for i, t := range kept {
		gap := src[end:t.off]
		w := t
		w.text = short.written(t)
		sep := ""
		switch {
		case i == 0:
		case ownLine(t) || ownLine(kept[i-1]):
			sep = "\n"
			before := kept[i-1]
			switch {
			case !ownLine(t) && (strings.HasPrefix(before.text, "//go:build") || strings.Contains(before.text, "+build")):
				sep = "\n\n" // a build constraint needs a blank line after it
			case before.kind == token.COMMENT && (t.kind == token.COMMENT || t.kind == token.IMPORT) && blankLine(gap):
				// The cgo tool takes the comments right above
				// import "C" for C code. One that stood apart
				// from them, or from the import, stays apart.
				sep = "\n\n"
			}
		case t.semi && t.kind != token.RPAREN && t.kind != token.RBRACE:
			// A statement or a declaration ends. A line break costs
			// what a semicolon would, and the tools an agent reads
			// with go by lines: a search shows the lines that match,
			// and a part of a file is asked for as a count of them.
			// Joined on one line, every match brought the rest of
			// its function along.
			sep = "\n"
		case kept[i-1].kind == token.LBRACE && t.kind != token.RBRACE && bytes.IndexByte(gap, '\n') >= 0:
			// A block opens, or a list of values, and the source
			// goes on below: so does the copy. The line that opens
			// a function, a loop or a branch then holds no more
			// than that.
			sep = "\n"
		case kept[i-1].kind == token.COMMA && len(out)-line >= wrap:
			sep = "\n" // a long list of values has no statement end to break at
		case needSpace(wrote[i-1].text, w.text):
			sep = " "
		}
		if opt.KeepLines && i > 0 {
			sep = written(sep, gap, out[line:])
		}
		put(sep, gap)
		switch {
		case w.text != t.text:
			splices = append(splices, plugin.Splice{Off: len(out), Del: len(w.text), Ins: []byte(t.text)})
		case short != nil && t.kind == token.IDENT && short.long[t.text] != "":
			return nil, nil, errors.New("a name of the file is also the short form of another")
		}
		out = append(out, w.text...)
		if at := strings.LastIndexByte(sep+w.text, '\n'); at >= 0 {
			line = len(out) - len(sep+w.text) + at + 1
		}
		wrote[i] = w
		end = t.end()
	}
	if len(kept) > 0 {
		put("\n", src[end:])
	} else {
		put("", src[end:])
	}

	// Self-check: the minified text must scan to the tokens written, apart
	// from semicolons and the names line, and parse if the original does.
	again, err := scan(out)
	if err == nil && head != "" {
		again = again[1:]
	}
	if err != nil || !sameTokens(content(wrote), content(again)) {
		return nil, nil, errors.New("minified source scans differently")
	}
	if file != nil && !parses(out) {
		return nil, nil, errors.New("minified source does not parse")
	}
	var pairs []plugin.Name
	if short != nil {
		pairs = short.list
	}
	return out, plugin.EncodeTable(splices, pairs), nil
}

// written is what stands before a token in a copy that keeps the lines of
// the source. sep is what a compact copy has there, gap what the source
// has, and last the line the copy is on.
//
// A token that starts a line of the source starts one of the copy, indented
// as it was; the comments and blank lines above it are gone. On a line, the
// spacing is the source's. Where a compact copy breaks a line that the
// source does not, after a comma on a very long line, the copy does too,
// and goes on at the line's indentation.
func written(sep string, gap, last []byte) string {
	indent := func(line []byte) string {
		return string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
	}
	if nl := bytes.LastIndexByte(gap, '\n'); nl >= 0 {
		if !strings.HasSuffix(sep, "\n") {
			sep = "\n"
		}
		return sep + indent(gap[nl+1:])
	}
	switch {
	case strings.Contains(sep, "\n"):
		return sep + indent(last)
	case len(bytes.Trim(gap, " \t")) == 0:
		return string(gap)
	case sep == "" && bytes.ContainsAny(gap, " \t"):
		return " " // a comment stood here, with space around it
	}
	return sep
}

// Retable returns the table that turns min, a copy as an agent left it,
// into src: the original its edit was merged into. The two must hold the
// same code, token for token; layout and comments are free. prev is the
// table the copy had, and the short names it lists stay as they are.
func (Plugin) Retable(min, src, prev []byte) ([]byte, error) {
	m, err := scan(min)
	if err != nil {
		return nil, err
	}
	o, err := scan(src)
	if err != nil {
		return nil, err
	}
	mNotes, oNotes := notes(m), notes(o)
	m, o = code(m), code(o)
	if len(m) != len(o) {
		return nil, errors.New("the copy does not hold the code of the original")
	}
	pairs, _ := plugin.TableNames(prev)
	long := map[string]string{}
	for _, n := range pairs {
		long[n.Short] = n.Long
	}
	var splices []plugin.Splice
	mEnd, oEnd := 0, 0
	differ := func(mOff, oOff int) {
		if gap := src[oEnd:oOff]; string(min[mEnd:mOff]) != string(gap) {
			splices = append(splices, plugin.Splice{Off: mEnd, Del: mOff - mEnd, Ins: gap})
		}
		mEnd, oEnd = mOff, oOff
	}
	// between records what differs from the last token to the next. A
	// comment that both have there is left out of it: Merge reads from
	// the table which comments of the original the copy shows.
	between := func(mOff, oOff int) {
		var a, b []tok // the comments each has here
		for len(mNotes) > 0 && mNotes[0].off < mOff {
			a, mNotes = append(a, mNotes[0]), mNotes[1:]
		}
		for len(oNotes) > 0 && oNotes[0].off < oOff {
			b, oNotes = append(b, oNotes[0]), oNotes[1:]
		}
		if string(min[mEnd:mOff]) == string(src[oEnd:oOff]) {
			mEnd, oEnd = mOff, oOff
			return
		}
		for _, pair := range common(a, b) {
			differ(a[pair[0]].off, b[pair[1]].off)
			mEnd, oEnd = a[pair[0]].end(), b[pair[1]].end()
		}
		differ(mOff, oOff)
	}
	for i, t := range m {
		between(t.off, o[i].off)
		switch {
		case t.kind == o[i].kind && t.text == o[i].text:
		case t.kind == token.IDENT && o[i].kind == token.IDENT && long[t.text] == o[i].text:
			splices = append(splices, plugin.Splice{Off: t.off, Del: len(t.text), Ins: []byte(o[i].text)})
		default:
			return nil, errors.New("the copy does not hold the code of the original")
		}
		mEnd, oEnd = t.end(), o[i].end()
	}
	between(len(min), len(src))
	return plugin.EncodeTable(splices, pairs), nil
}

// notes returns the comments among toks.
func notes(toks []tok) []tok {
	var out []tok
	for _, t := range toks {
		if t.kind == token.COMMENT {
			out = append(out, t)
		}
	}
	return out
}

// common pairs the comments of a with those of b that have the same text,
// in order, as many as can be: a longest common subsequence. Above a
// million pairs to try it gives up and pairs none.
func common(a, b []tok) [][2]int {
	if len(a) == 0 || len(b) == 0 || len(a)*len(b) > 1<<20 {
		return nil
	}
	// best[i][j] is how many of a[i:] and b[j:] can be paired.
	best := make([][]int, len(a)+1)
	for i := range best {
		best[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i].text == b[j].text {
				best[i][j] = best[i+1][j+1] + 1
			} else {
				best[i][j] = max(best[i+1][j], best[i][j+1])
			}
		}
	}
	var pairs [][2]int
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch {
		case a[i].text == b[j].text:
			pairs = append(pairs, [2]int{i, j})
			i, j = i+1, j+1
		case best[i+1][j] >= best[i][j+1]:
			i++
		default:
			j++
		}
	}
	return pairs
}

// code drops the comments and the semicolons from toks.
func code(toks []tok) []tok {
	out := make([]tok, 0, len(toks))
	for _, t := range toks {
		if t.kind != token.SEMICOLON && t.kind != token.COMMENT {
			out = append(out, t)
		}
	}
	return out
}

// content drops the semicolons from toks.
func content(toks []tok) []tok {
	out := make([]tok, 0, len(toks))
	for _, t := range toks {
		if t.kind != token.SEMICOLON {
			out = append(out, t)
		}
	}
	return out
}

func sameTokens(a, b []tok) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].kind != b[i].kind || a[i].text != b[i].text {
			return false
		}
	}
	return true
}

// parse returns the syntax tree of src, or nil if src has a syntax error.
func parse(src []byte) *ast.File {
	f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	return f
}

func parses(src []byte) bool { return parse(src) != nil }

func isWord(c byte) bool {
	return c == '_' || c >= 0x80 || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// needSpace reports whether a and b would scan as something else if joined.
func needSpace(a, b string) bool {
	if a == "import" && b == `"C"` {
		// The cgo tool puts `_ "unsafe"` where "C" is and leaves the rest
		// of the line alone, so the keyword must stand apart.
		return true
	}
	la, fb := a[len(a)-1], b[0]
	if isWord(la) && isWord(fb) {
		return true
	}
	const plain = "(){}[],;"
	if (isWord(la) || strings.IndexByte(plain, la) >= 0) && strings.IndexByte(plain, fb) >= 0 ||
		strings.IndexByte(plain, la) >= 0 && isWord(fb) {
		return false
	}
	toks, err := scan([]byte(a + b))
	return err != nil || len(toks) != 2 || toks[0].text != a || toks[1].text != b
}
