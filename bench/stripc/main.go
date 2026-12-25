// stripc root out < list: writes each listed Go file to out without comments, gofmt layout.
package main

import (
	"bufio"
	"bytes"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
)

func main() {
	root, out := os.Args[1], os.Args[2]
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		rel := sc.Text()
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, filepath.Join(root, rel), nil, parser.SkipObjectResolution)
		if err != nil {
			panic(err)
		}
		var buf bytes.Buffer
		if err := (&printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 8}).Fprint(&buf, fset, f); err != nil {
			panic(err)
		}
		dst := filepath.Join(out, rel)
		os.MkdirAll(filepath.Dir(dst), 0o755)
		os.WriteFile(dst, buf.Bytes(), 0o644)
	}
}
