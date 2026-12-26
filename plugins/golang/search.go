package golang

import "strings"

// SearchPattern makes the spaces of a pattern optional.
//
// A copy has none of the spaces gofmt writes: "func (d *T) f(a int, b
// string) error {" is "func(d*T)f(a int,b string)error{" there. An agent
// writes its pattern for the code it knows, `func \(d \*T\) f`, and in the
// copies that found nothing, without a word. It then read the file to find
// the function. A space the copy keeps, between two words, is still matched
// by a space that may be there.
//
// Made optional: a space, a tab and \s, written plainly or after a
// backslash. "One or more" of them becomes "any number". Left as written: a
// character class, and a space that already may be absent or is counted.
func (Plugin) SearchPattern(pattern string) string {
	if strings.Contains(pattern, "(?x") {
		return pattern // such a pattern ignores its own spaces
	}
	var b strings.Builder
	class := false
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		var space string
		switch {
		case c == '\\' && i+1 < len(pattern):
			i++
			if next := pattern[i]; !class && (next == ' ' || next == 't' || next == 's') {
				if space = pattern[i-1 : i+1]; next == ' ' {
					space = " "
				}
				break
			}
			b.WriteString(pattern[i-1 : i+1])
			continue
		case (c == ' ' || c == '\t') && !class:
			space = string(c)
		default:
			if c == '[' {
				class = true
			} else if c == ']' {
				class = false
			}
			b.WriteByte(c)
			continue
		}
		b.WriteString(space)
		next := byte(0)
		if i+1 < len(pattern) {
			next = pattern[i+1]
		}
		switch next {
		case '+':
			b.WriteByte('*')
			i++
		case '*', '?', '{':
		default:
			b.WriteByte('?')
		}
	}
	return b.String()
}
