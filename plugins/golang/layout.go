package golang

import (
	"bytes"
	"go/format"
	"strings"
)

// maxDiff is how many lines two texts may differ in for pair to line them
// up. The search keeps what it found for every line that differs so far, so
// its memory grows with the square of that number: 16 MB at this limit.
const maxDiff = 2000

// laid carries an edit into a file that gofmt would change, and lays the
// edit out as gofmt does. orig is the file, base what gofmt makes of it, and
// typed the file with the edit in it as Merge wrote it: what the edit added
// is spaced and indented as it was typed into the copy.
//
// What gofmt makes of typed is the edit as it should look. Where that
// differs from base, line by line, is the edit. Those lines go into orig in
// the place of the lines that base has them for, and every other line of
// orig stays as it is, to the byte: gofmt is not let loose on a file that
// was not its own.
//
// Lines of base and of orig that differ in spacing alone stand for each
// other. Where gofmt joined, split, dropped or rewrote lines there are no
// such pairs, only a stretch of base for a stretch of orig. An edit next to
// such a stretch leaves it alone; an edit inside one takes gofmt's lines
// for all of it.
//
// The result is checked: gofmt must make of it what it makes of typed, to
// the byte. ok is false if it does not, or if the texts differ in too many
// lines to line up; Merge then keeps typed.
func laid(orig, base, typed []byte) (out []byte, ok bool) {
	theirs, err := format.Source(typed)
	if err != nil {
		return nil, false
	}
	if bytes.Equal(theirs, base) {
		return orig, true // the edit changed nothing gofmt keeps
	}
	o, b, t := splitLines(orig), splitLines(base), splitLines(theirs)
	bt, ok := pair(b, t, maxDiff) // the line of theirs that a line of base stays as
	if !ok {
		return nil, false
	}
	bo, ok := pair(bare(b), bare(o), maxDiff) // the line of orig that a line of base stands for
	if !ok {
		return nil, false
	}
	// added[p] is the stretch of theirs that the edit puts in front of
	// line p of base: after the last line before it that the edit keeps.
	added := make([][2]int, len(b)+1)
	tAt, p := 0, 0
	for i := range b {
		if bt[i] >= 0 {
			added[p] = [2]int{tAt, bt[i]}
			tAt, p = bt[i]+1, i+1
		}
	}
	added[p] = [2]int{tAt, len(t)}

	write := func(lines ...string) {
		for _, line := range lines {
			if n := len(out); n > 0 && out[n-1] != '\n' {
				out = append(out, '\n') // after a last line that did not end
			}
			out = append(out, line...)
		}
	}
	oAt := 0 // the lines of orig before this one are dealt with
	for i := 0; i <= len(b); {
		if i == len(b) || bo[i] >= 0 {
			// A line that orig has too, or the end. What the edit
			// adds here goes right after the line before; lines
			// that only orig has, which gofmt drops, come after it.
			upto := len(o)
			if i < len(b) {
				upto = bo[i]
			}
			write(t[added[i][0]:added[i][1]]...)
			write(o[oAt:upto]...)
			if i == len(b) {
				break
			}
			if bt[i] >= 0 {
				write(o[bo[i]]) // the edit keeps the line: as orig has it
			}
			oAt = bo[i] + 1
			i++
			continue
		}
		// A stretch of base that orig has in other lines.
		x, y := i, i
		for y < len(b) && bo[y] < 0 {
			y++
		}
		upto := len(o)
		if y < len(b) {
			upto = bo[y]
		}
		touched := false
		for k := x; k < y; k++ {
			if bt[k] < 0 || k > x && added[k][0] < added[k][1] {
				touched = true
			}
		}
		write(t[added[x][0]:added[x][1]]...)
		if !touched {
			write(o[oAt:upto]...)
		} else {
			for k := x; k < y; k++ {
				if k > x {
					write(t[added[k][0]:added[k][1]]...)
				}
				if bt[k] >= 0 {
					write(t[bt[k]])
				}
			}
		}
		oAt, i = upto, y
	}
	if again, err := format.Source(out); err != nil || !bytes.Equal(again, theirs) {
		return nil, false
	}
	return out, true
}

// splitLines cuts src into its lines, each with its line break.
func splitLines(src []byte) []string {
	lines := strings.SplitAfter(string(src), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// bare returns the lines without their spacing: lines that gofmt only
// indents or spaces otherwise are the same line then.
func bare(lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\n' {
				return -1
			}
			return r
		}, line)
	}
	return out
}

// pair lines up two lists of lines. For each line of a it returns the index
// of the equal line of b that it stays as, or -1 if the line is gone; the
// lines of b that are not named are new. As many lines stay as can: the
// pairs follow a shortest edit script, found as Myers finds it. ok is false,
// and the search given up, when more than limit lines are gone or new.
func pair(a, b []string, limit int) (to []int, ok bool) {
	to = make([]int, len(a))
	for i := range to {
		to[i] = -1
	}
	// The same start and the same end need no search.
	lo := 0
	for lo < len(a) && lo < len(b) && a[lo] == b[lo] {
		to[lo] = lo
		lo++
	}
	aHi, bHi := len(a), len(b)
	for aHi > lo && bHi > lo && a[aHi-1] == b[bHi-1] {
		aHi--
		bHi--
		to[aHi] = bHi
	}
	a, b = a[lo:aHi], b[lo:bHi]
	n, m := len(a), len(b)
	if n == 0 || m == 0 {
		return to, true
	}
	most := min(n+m, limit)
	// v[most+k] is how far into a the best path on diagonal k has come,
	// k being lines of a passed less lines of b passed. Round d finds
	// the best paths with d lines gone or new. before[d] is v as round d
	// found it, cut to the diagonals that round reads: the way back.
	v := make([]int32, 2*most+2)
	type window struct {
		lo int
		v  []int32
	}
	var before []window
	rounds := -1
	for d := 0; d <= most && rounds < 0; d++ {
		w := window{lo: max(most-d-1, 0)}
		w.v = append(w.v, v[w.lo:min(most+d+2, len(v))]...)
		before = append(before, w)
		for k := -d; k <= d; k += 2 {
			var x int32
			if k == -d || k != d && v[most+k-1] < v[most+k+1] {
				x = v[most+k+1] // a line of b is new
			} else {
				x = v[most+k-1] + 1 // a line of a is gone
			}
			y := x - int32(k)
			for int(x) < n && int(y) < m && a[x] == b[y] {
				x++
				y++
			}
			v[most+k] = x
			if int(x) >= n && int(y) >= m {
				rounds = d
				break
			}
		}
	}
	if rounds < 0 {
		return nil, false
	}
	x, y := n, m
	for d := rounds; d > 0; d-- {
		w := before[d]
		at := func(k int) int { return int(w.v[most+k-w.lo]) }
		k := x - y
		from := k - 1 // the diagonal the path came from
		if k == -d || k != d && at(k-1) < at(k+1) {
			from = k + 1
		}
		px := at(from)
		py := px - from
		start := px // where on diagonal k the lines that stay begin
		if from == k-1 {
			start++
		}
		for x > start {
			x, y = x-1, y-1
			to[lo+x] = lo + y
		}
		x, y = px, py
	}
	for x > 0 {
		x, y = x-1, y-1
		to[lo+x] = lo + y
	}
	return to, true
}
