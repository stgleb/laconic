// Package golang is the laconic plugin for Go source files.
//
// Minify removes indentation and every space between tokens that the scanner
// does not need. Newlines, comments and string literals are kept byte for
// byte, so line numbers are unchanged. Restore is gofmt.
package golang

import (
	"bytes"
	"errors"
	"fmt"
	"go/format"
	"go/scanner"
	"go/token"
	"slices"
	"strings"

	"github.com/stgleb/laconic/plugin"
)

func init() { plugin.Register(Plugin{}) }

// Plugin implements plugin.Plugin for Go.
type Plugin struct{}

func (Plugin) Name() string { return "go" }

func (Plugin) Match(rel string) bool { return strings.HasSuffix(rel, ".go") }

func (Plugin) Restore(min []byte) ([]byte, error) { return format.Source(min) }

type tok struct {
	kind token.Token
	text string
	off  int
}

// scan tokenizes src, leaving out the semicolons the scanner inserts itself.
func scan(src []byte) ([]tok, error) {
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
	for {
		pos, kind, lit := s.Scan()
		if kind == token.EOF {
			break
		}
		if kind == token.SEMICOLON && lit != ";" {
			continue
		}
		text := lit
		if text == "" {
			text = kind.String()
		}
		toks = append(toks, tok{kind, text, file.Offset(pos)})
	}
	return toks, firstErr
}

func (Plugin) Minify(src []byte) ([]byte, error) {
	if bytes.IndexByte(src, '\r') >= 0 {
		return nil, errors.New("carriage returns are not supported")
	}
	toks, err := scan(src)
	if err != nil {
		return nil, err
	}
	// Pass 1: for each token, the newlines before it and its source column.
	type place struct {
		newlines, col int
		first         bool // first token on its line
		tabs          int
	}
	places := make([]place, len(toks))
	end := 0 // offset in src just past the previous token
	gap := func(to int) (newlines int, err error) {
		for _, c := range src[end:to] {
			switch c {
			case '\n':
				newlines++
			case ' ', '\t':
			default:
				return 0, fmt.Errorf("unexpected byte %q between tokens", c)
			}
		}
		return newlines, nil
	}
	for i, t := range toks {
		if t.off < end || t.off+len(t.text) > len(src) || string(src[t.off:t.off+len(t.text)]) != t.text {
			return nil, errors.New("token text does not match the source")
		}
		n, err := gap(t.off)
		if err != nil {
			return nil, err
		}
		places[i] = place{newlines: n, col: t.off - 1 - bytes.LastIndexByte(src[:t.off], '\n'), first: n > 0 || i == 0}
		end = t.off + len(t.text)
	}
	trailing, err := gap(len(src))
	if err != nil {
		return nil, err
	}

	// gofmt places a comment by comparing its column with the next token's,
	// and rewrites an unindented comment that sits right above code as a doc
	// comment. So a run of comment lines and the code line after it keep
	// just enough tabs to order their columns as in the source, with column
	// zero staying at zero.
	for i := 0; i < len(toks); {
		if !places[i].first || toks[i].kind != token.COMMENT {
			i++
			continue
		}
		j := i
		for j < len(toks) && places[j].first && toks[j].kind == token.COMMENT {
			j++
		}
		if j < len(toks) && places[j].first {
			j++ // the code line after the comments
		}
		cols := []int{0}
		for k := i; k < j; k++ {
			cols = append(cols, places[k].col)
		}
		slices.Sort(cols)
		cols = slices.Compact(cols)
		for k := i; k < j; k++ {
			places[k].tabs, _ = slices.BinarySearch(cols, places[k].col)
		}
		i = j
	}

	// Pass 2: write the tokens.
	out := make([]byte, 0, len(src))
	for i, t := range toks {
		pl := places[i]
		out = append(out, strings.Repeat("\n", pl.newlines)...)
		if pl.first {
			out = append(out, strings.Repeat("\t", pl.tabs)...)
		} else if needSpace(toks[i-1].text, t.text) {
			out = append(out, ' ')
		}
		out = append(out, t.text...)
	}
	out = append(out, strings.Repeat("\n", trailing)...)

	// Self-check: the minified text must scan to the same tokens.
	again, err := scan(out)
	if err != nil || len(again) != len(toks) {
		return nil, errors.New("minified source scans differently")
	}
	for i := range toks {
		if toks[i].kind != again[i].kind || toks[i].text != again[i].text {
			return nil, errors.New("minified source scans differently")
		}
	}
	return out, nil
}

func isWord(c byte) bool {
	return c == '_' || c >= 0x80 || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// needSpace reports whether a and b would scan as something else if joined.
func needSpace(a, b string) bool {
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
