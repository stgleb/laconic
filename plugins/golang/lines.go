package golang

import (
	"bytes"
	"errors"
	"sort"
)

// Lines says where the code on the given lines of src, counted from 1, is in
// min, a copy of src in any layout: for each line, the line of min that holds
// the first token src has on that line or after it. A line that is a comment
// is answered with the code below it, and a line past the last token with 0.
//
// It is how a place that a compiler or a test names in the real file is found
// in the copy an agent has. The two must hold the same code, token for token.
func (Plugin) Lines(src, min []byte, lines []int) ([]int, error) {
	o, err := scan(src)
	if err != nil {
		return nil, err
	}
	m, err := scan(min)
	if err != nil {
		return nil, err
	}
	// Comments are left out on both sides: the names line of a copy, the
	// comments an agent wrote, and the directives both have.
	o, m = code(o), code(m)
	same := len(o) == len(m)
	for i := 0; same && i < len(o); i++ {
		same = o[i].kind == m[i].kind
	}
	if !same {
		return nil, errors.New("the copy does not hold the code of the original")
	}
	starts := []int{0} // where each line of src begins
	for i, c := range src {
		if c == '\n' && i+1 < len(src) {
			starts = append(starts, i+1)
		}
	}
	out := make([]int, len(lines))
	for k, line := range lines {
		if line < 1 || line > len(starts) {
			continue
		}
		if i := sort.Search(len(o), func(i int) bool { return o[i].off >= starts[line-1] }); i < len(o) {
			out[k] = 1 + bytes.Count(min[:m[i].off], []byte("\n"))
		}
	}
	return out, nil
}
