package golang

import (
	"bytes"
	"fmt"
	"go/format"
	"go/parser"
	"go/token"
	"sort"
	"strings"

	"github.com/stgleb/laconic/plugin"
)

// Merge carries an edit of a minified copy into orig.
//
// The tokens of both are lined up. Between two tokens that are still
// neighbours, the original bytes go back in: spacing, line breaks, comments.
// Around the edit, a comment stays with the token it belongs to: the rest of
// the line after a token is that token's, the lines above a token are the
// next token's. New tokens are written as typed, and gofmt then lays them
// out: all of the file if orig was gofmt-formatted, otherwise the lines of
// the edit and no others (laid). If that cannot be done they stay as typed,
// their statements on lines of their own at the indentation in force.
//
// Where the copy shows names in a short form, table says which, and the
// short forms in edited are turned back first. A name typed in full is taken
// as it is.
//
// The table also says which comments of orig the copy showed before it was
// edited: those the table does not put back. A minified copy shows
// directives only. A copy kept as an agent wrote it shows the agent's
// comments too, and those are lined up like code: one that is gone from
// edited, or reads differently there, was taken out or reworded. Without
// a table the copy is taken for a minified one.
func (Plugin) Merge(orig, edited, table []byte) ([]byte, error) {
	pairs, err := plugin.TableNames(table)
	if err != nil {
		return nil, err
	}
	oAll, err := scan(orig)
	if err != nil {
		return nil, err
	}
	if len(pairs) > 0 {
		if edited, err = cutNames(edited); err != nil {
			return nil, err
		}
	}
	eAll, err := scan(edited)
	if err != nil {
		return nil, err
	}
	show, err := shown(orig, table)
	if err != nil {
		return nil, err
	}
	o, e := content(keepAlso(orig, oAll, show)), content(eAll)
	oGap, eGap := gaps(orig, o), gaps(edited, e)
	long := map[string]string{}
	for _, p := range pairs {
		long[p.Short] = p.Long
	}
	for j := range e {
		if name, ok := long[e[j].text]; ok && e[j].kind == token.IDENT {
			e[j].text = name
		}
	}
	match := align(o, e) // match[j] is the index in o of e[j], or -1
	settle(o, e, match, oGap, eGap)

	kept := make([]bool, len(o)) // which tokens of o are still there
	for _, i := range match {
		if i >= 0 {
			kept[i] = true
		}
	}

	// A comment the copy showed and no longer has was above other lines
	// of comment, perhaps, that the copy never showed. Those were not
	// the agent's to take out: they pass to the token that follows.
	for i := 0; i+1 < len(o); i++ {
		if o[i].kind != token.COMMENT || kept[i] {
			continue
		}
		tail, lead := splitGap(oGap[i])
		next, below := splitGap(oGap[i+1])
		if hasComment(lead) && next != "" {
			oGap[i], oGap[i+1] = tail, next+lead+below
		}
	}

	// base is orig as gofmt lays it out, if gofmt can read it. A file that
	// is laid out like that already is formatted again as a whole.
	base, err := format.Source(orig)
	readable := err == nil
	formatted := readable && bytes.Equal(base, orig)

	var out []byte
	depth, braces, header, headerDepth := 0, 0, false, 0
	// carry is the comment that ended the line of the last kept token,
	// held back while new tokens make that line longer.
	carry := ""
	for j := 0; j <= len(e); j++ {
		// The tokens on either side of this gap, as indexes into o: -1 is
		// the start of the file, len(o) the end, none means a new token.
		const none = -2
		a, b := -1, len(o)
		if j > 0 {
			if a = match[j-1]; a < 0 {
				a = none
			}
		}
		if j < len(e) {
			if b = match[j]; b < 0 {
				b = none
			}
		}
		typed := eGap[j]
		switch {
		case a != none && b == a+1:
			out = append(out, oGap[b]...)
			carry = ""
		default:
			breaks := strings.ContainsAny(typed, ";\n")
			ends := breaks || j == len(e) || e[j].text == "}" // a statement ends here
			var tail, lead string
			switch {
			case a == -1:
				tail = oGap[0] // a file's opening comment stays on top
			case a != none:
				// What followed the token on its line. The tokens
				// between it and the line's end are all gone.
				stop := b
				if b == none {
					stop = len(o)
				}
				rest := ""
				for k := a + 1; k <= stop && rest == ""; k++ {
					if k > a+1 && kept[k-1] {
						break
					}
					rest, _ = splitGap(oGap[k])
				}
				if ends {
					tail = rest
				} else {
					carry = rest // new tokens follow on the same line
				}
			case ends:
				tail, carry = carry, ""
			}
			if b != none {
				carry = ""
			}
			if b != none && b > 0 && (breaks || j == 0 || e[j-1].text == "{") {
				_, lead = splitGap(oGap[b])
			}
			if !hasComment(tail) {
				tail = ""
			}
			if !hasComment(lead) {
				lead = ""
			}
			if tail != "" && j > 0 && e[j-1].kind == token.COMMENT && strings.HasPrefix(e[j-1].text, "//") {
				// A line comment was typed where this one ended the
				// line. Written after it, the old one would become
				// part of it: it gets the next line to itself.
				tail = "\n" + indentOf(out) + strings.TrimLeft(tail, " \t")
			}
			switch {
			case tail == "" && lead == "":
				// Keep a blank line that was here before the edit.
				blank := breaks && (a >= 0 && strings.Contains(oGap[a+1], "\n\n") ||
					b > 0 && b < len(o) && strings.Contains(oGap[b], "\n\n") ||
					// A new declaration at the top level is set apart,
					// together with the comment written above it.
					b == none && depth == 0 && braces == 0 && j > 0 && startsDecl(e, eGap, match, j))
				switch {
				case j < len(e) && e[j].kind == token.COMMENT && strings.Contains(typed, ";") && !strings.Contains(typed, "\n"):
					// A comment typed after a semicolon opens the next
					// statement; it does not trail the one before.
					typed = "\n" + indentOf(out)
				case blank:
					typed = "\n\n" + indentOf(out)
				case !formatted && (typed == "\n" || !header && strings.Contains(typed, ";")):
					// What gofmt would do for a formatted file: a new
					// statement, typed after a semicolon or on a bare
					// new line as a copy has them, gets a line at the
					// indentation in force.
					typed = "\n" + indentOf(out)
				}
				out = append(out, typed...)
			case lead == "":
				indent := ""
				if !formatted {
					indent = indentOf(out)
				}
				out = append(append(out, tail...), indent...)
			default:
				if tail == "" {
					tail = "\n"
				}
				if j > 0 && e[j-1].kind == token.COMMENT && match[j-1] < 0 && strings.Count(typed, "\n") == 1 {
					// A comment typed right above a token joins the
					// comment that is above it already.
					lead = strings.TrimLeft(lead, "\n")
				}
				out = append(append(out, tail...), lead...)
			}
		}
		if j == len(e) {
			break
		}
		switch t := e[j].text; t {
		case "for", "if", "switch", "select":
			header, headerDepth = true, depth
		case "(", "[":
			depth++
		case ")", "]":
			depth--
		case "{":
			braces++
			if header && depth == headerDepth {
				header = false
			}
		case "}":
			braces--
		}
		out = append(out, e[j].text...)
	}

	if err := taken(orig, out, pairs, o); err != nil {
		return nil, err
	}
	if formatted {
		if out, err = format.Source(out); err != nil {
			return nil, err
		}
	} else if _, err := scan(out); err != nil {
		return nil, err
	} else if readable {
		// gofmt would change the file somewhere. It lays out what the
		// edit changed, and nothing else.
		if with, ok := laid(orig, base, out); ok {
			out = with
		}
	}
	// What is left must be a Go file, if the original was one. go/format
	// does not see to that: it takes a list of declarations or statements
	// for source as well, and no text at all. A copy that was emptied, or
	// lost its package clause, would empty the original or break it.
	if parses(orig) {
		if _, err := parser.ParseFile(token.NewFileSet(), "", out, parser.SkipObjectResolution); err != nil {
			return nil, fmt.Errorf("edited source does not parse: %v", err)
		}
	}
	return out, nil
}

// shown returns a test for the comments of orig that the copy shows: the
// ones that lie outside everything the table puts back.
func shown(orig, table []byte) (func(tok) bool, error) {
	if len(table) == 0 {
		return nil, nil
	}
	splices, err := plugin.TableSplices(table)
	if err != nil {
		return nil, err
	}
	// put[i] is where the bytes of splice i start in orig, and end.
	put := make([][2]int, len(splices))
	shift := 0
	for i, s := range splices {
		put[i] = [2]int{s.Off + shift, s.Off + shift + len(s.Ins)}
		shift += len(s.Ins) - s.Del
	}
	return func(t tok) bool {
		// The first splice that ends after the comment starts.
		i := sort.Search(len(put), func(i int) bool { return put[i][1] > t.off })
		return i == len(put) || put[i][0] >= t.end()
	}, nil
}

// declares reports whether a token of this kind opens a declaration that
// gofmt-formatted code sets apart with a blank line at the top level.
func declares(kind token.Token) bool {
	return kind == token.FUNC || kind == token.TYPE || kind == token.VAR || kind == token.CONST
}

// startsDecl reports whether e[j] is where a new declaration begins: the
// first line of the comment above it, or its keyword if it has none.
func startsDecl(e []tok, eGap []string, match []int, j int) bool {
	k := j
	for k < len(e) && e[k].kind == token.COMMENT {
		k++
	}
	return k < len(e) && match[k] < 0 && declares(e[k].kind) && docStart(e, eGap, k) == j
}

// docStart returns the index of the first comment in the lines right above
// e[j], or j if there is none.
func docStart(e []tok, eGap []string, j int) int {
	for j > 0 && e[j-1].kind == token.COMMENT && strings.Contains(eGap[j], "\n") && strings.ContainsAny(eGap[j-1], "\n;") {
		j--
	}
	return j
}

// cutNames removes the names line from an edited copy, wherever the edit
// left it. What the short forms stand for is read from the table instead.
func cutNames(src []byte) ([]byte, error) {
	toks, err := scan(src)
	if err != nil {
		return nil, err
	}
	var out []byte
	end := 0
	for _, t := range toks {
		if t.kind == token.COMMENT && strings.HasPrefix(t.text, namesPrefix) {
			out = append(out, src[end:t.off]...)
			end = t.end()
			if end < len(src) && src[end] == '\n' {
				end++
			}
		}
	}
	if end == 0 {
		return src, nil
	}
	return append(out, src[end:]...), nil
}

// taken reports an edit that uses a name the copy shows in short form for
// something new of another kind: a variable named like a function, a second
// function of the same name, a field named like a variable. Such an edit
// most likely took a short form for a free name. Another variable of a name
// that is a variable already, such as err, is fine.
func taken(orig, merged []byte, pairs []plugin.Name, o []tok) error {
	if len(pairs) == 0 {
		return nil
	}
	before, after := parse(orig), parse(merged)
	if before == nil || after == nil {
		return nil
	}
	inUse := map[string]bool{}
	for _, t := range o {
		inUse[t.text] = t.kind == token.IDENT || inUse[t.text]
	}
	had, has := decls(before), decls(after)
	for _, p := range pairs {
		was, now := had[p.Long], has[p.Long]
		if inUse[p.Long] && (now[atTop] > was[atTop] || now[asMember] > 0 && was[asMember] == 0 || now[inFunc] > 0 && was[inFunc] == 0) {
			return fmt.Errorf("the edit declares a new %s, but %s, shown as %s, already names something else in this file; use another name", p.Long, p.Long, p.Short)
		}
	}
	return nil
}

// gaps returns the text before each token and, last, after the final one.
func gaps(src []byte, toks []tok) []string {
	g := make([]string, len(toks)+1)
	end := 0
	for i, t := range toks {
		g[i] = string(src[end:t.off])
		end = t.end()
	}
	g[len(toks)] = string(src[end:])
	return g
}

// splitGap cuts a gap after its first line break: the part before belongs
// to the token on its left, the part after to the token on its right.
func splitGap(g string) (tail, lead string) {
	i := strings.IndexByte(g, '\n')
	if i < 0 {
		return "", ""
	}
	return g[:i+1], g[i+1:]
}

func hasComment(g string) bool { return strings.Contains(g, "//") || strings.Contains(g, "/*") }

// indentOf returns the indentation of the last line of out that has text.
func indentOf(out []byte) string {
	out = bytes.TrimRight(out, " \t\n")
	line := out[bytes.LastIndexByte(out, '\n')+1:]
	return string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
}

// align matches tokens of e to tokens of o in order (a longest common
// subsequence) and returns, for each token of e, its index in o or -1.
func align(o, e []tok) []int {
	same := func(x, y tok) bool { return x.kind == y.kind && x.text == y.text }
	match := make([]int, len(e))
	for j := range match {
		match[j] = -1
	}
	lo := 0
	for lo < len(o) && lo < len(e) && same(o[lo], e[lo]) {
		match[lo] = lo
		lo++
	}
	oHi, eHi := len(o), len(e)
	for oHi > lo && eHi > lo && same(o[oHi-1], e[eHi-1]) {
		oHi--
		eHi--
		match[eHi] = oHi
	}
	n, m := oHi-lo, eHi-lo
	if n == 0 || m == 0 || n*m > 1<<24 {
		return match // nothing left, or too much: treat the middle as rewritten
	}
	// table[i*(m+1)+j] is the longest match of o[lo+i:oHi] and e[lo+j:eHi].
	table := make([]int32, (n+1)*(m+1))
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case same(o[lo+i], e[lo+j]):
				table[i*(m+1)+j] = table[(i+1)*(m+1)+j+1] + 1
			case table[(i+1)*(m+1)+j] >= table[i*(m+1)+j+1]:
				table[i*(m+1)+j] = table[(i+1)*(m+1)+j]
			default:
				table[i*(m+1)+j] = table[i*(m+1)+j+1]
			}
		}
	}
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case same(o[lo+i], e[lo+j]):
			match[lo+j] = lo + i
			i++
			j++
		case table[(i+1)*(m+1)+j] >= table[i*(m+1)+j+1]:
			i++
		default:
			j++
		}
	}
	return match
}

// settle moves each run of removed or added tokens to where it most likely
// begins. An alignment is often not unique: removing "func B() {...}" in
// front of "func C" can as well be read as removing "B() {...} func". Of
// the equivalent readings, the one whose ends fall on statement or line
// boundaries is kept.
func settle(o, e []tok, match []int, oGap, eGap []string) {
	same := func(x, y tok) bool { return x.kind == y.kind && x.text == y.text }
	back := make([]int, len(o)) // back[i] is the index in e of o[i], or -1
	for i := range back {
		back[i] = -1
	}
	for j, i := range match {
		if i >= 0 {
			back[i] = j
		}
	}
	boundary := func(gap string) int {
		n := strings.Count(gap, "\n")
		if n == 0 && strings.Contains(gap, ";") {
			n = 1
		}
		return min(n, 2)
	}
	// anchor looks at the token next to a run seq[s:t) of tokens without
	// a partner. The alignment pairs the first tokens of both sides, and
	// the last, before it looks at anything else. So when a statement is
	// put in front of one that begins alike and changes a little itself,
	// "if a {...}; if n, ..." for "if _, ...", the old "if" is paired with
	// the new statement's, and the comment above it goes there too. If
	// the run holds the same token again, and the tokens up to there are
	// whole statements, the partner is moved to that one: the nearest to
	// the far end of the run, where the tokens line up again. With before
	// set it is the token in front of the run, otherwise the one behind.
	anchor := func(seq []tok, to, from []int, gap []string, before bool) {
		for s := 0; s < len(seq); s++ {
			if to[s] >= 0 {
				continue
			}
			t := s
			for t < len(seq) && to[t] < 0 {
				t++
			}
			now, at := boundary(gap[s])+boundary(gap[t]), -1
			switch {
			case before && s > 0:
				// Where the statements would begin: on a line of
				// their own, or first in a block.
				begin := boundary(gap[s-1])
				if begin == 0 && (s == 1 || seq[s-2].text == "{") {
					begin = 1
				}
				for k := t - 2; k >= s && begin > 0; k-- {
					if same(seq[k], seq[s-1]) && boundary(gap[k]) > 0 && begin+boundary(gap[k]) > now {
						at = k
						break
					}
				}
				if at >= 0 {
					to[at], to[s-1] = to[s-1], -1
					from[to[at]] = at
				}
			case !before && t < len(seq):
				end := boundary(gap[t+1])
				if end == 0 && (t+1 == len(seq) || seq[t+1].text == "}") {
					end = 1
				}
				for k := s + 1; k < t && end > 0; k++ {
					if same(seq[k], seq[t]) && boundary(gap[k+1]) > 0 && boundary(gap[k+1])+end > now {
						at = k
						break
					}
				}
				if at >= 0 {
					to[at], to[t] = to[t], -1
					from[to[at]] = at
				}
			}
			s = t
		}
	}
	// slide works on a run seq[s:t) of tokens without a partner; to[i] is
	// the partner of seq[i] and from[] the other direction.
	slide := func(seq []tok, to, from []int, gap []string) {
		for s := 0; s < len(seq); s++ {
			if to[s] >= 0 {
				continue
			}
			t := s
			for t < len(seq) && to[t] < 0 {
				t++
			}
			left := func() bool {
				if s == 0 || to[s-1] < 0 || !same(seq[s-1], seq[t-1]) {
					return false
				}
				to[t-1], to[s-1] = to[s-1], -1
				from[to[t-1]] = t - 1
				s, t = s-1, t-1
				return true
			}
			right := func() bool {
				if t == len(seq) || to[t] < 0 || !same(seq[s], seq[t]) {
					return false
				}
				to[s], to[t] = to[t], -1
				from[to[s]] = s
				s, t = s+1, t+1
				return true
			}
			for left() {
			}
			best, bestAt := -1, s
			for {
				if score := boundary(gap[s]) + boundary(gap[t]); score >= best {
					best, bestAt = score, s
				}
				if !right() {
					break
				}
			}
			for s > bestAt {
				left()
			}
			s = t
		}
	}
	for _, before := range []bool{true, false} {
		anchor(o, back, match, oGap, before)
		anchor(e, match, back, eGap, before)
	}
	slide(o, back, match, oGap)
	slide(e, match, back, eGap)
}
