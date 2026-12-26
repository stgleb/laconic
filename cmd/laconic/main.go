// Command laconic keeps whitespace-minified copies of a repository's source
// files under .laconic/mirror.
// Command laconic keeps whitespace-minified copies of a repository's source
// files under .laconic/mirror.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/stgleb/laconic/internal/hook"
	"github.com/stgleb/laconic/internal/mirror"
	_ "github.com/stgleb/laconic/plugins/golang"
)

const usage = `usage: laconic [-C dir] <command>

  init     enable plugins in laconic.json and build the whole mirror
  sync     re-minify changed files; merge edits of mirror copies back
  status   show what is mirrored and how much smaller it is
  verify   check that every mirror copy restores to its original
  hook     answer a Claude Code hook event read from standard input:
           hook session-start | pre-tool-use | post-tool-use |
           post-tool-use-failure
  textconv <file>
           print a file in compact form; the hooks make this git's filter
           for the shell commands of a session. Run anywhere but in dir,
           it prints the file as it is
`

func main() {
	dir := flag.String("C", ".", "run as if started in `dir`")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()
	var err error
	switch flag.Arg(0) {
	case "hook":
		// Claude Code names the project itself; -C has no say here.
		err = hook.Run(flag.Arg(1), os.Stdin, os.Stdout)
	case "textconv":
		// git names the file, and runs this at the top of the work tree
		// it shows; -C says which repository the filter is for.
		err = hook.Textconv(*dir, flag.Arg(1), os.Stdout)
	default:
		err = run(*dir, flag.Arg(0))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "laconic:", err)
		os.Exit(1)
	}
}

func run(dir, cmd string) error {
	root, err := mirror.Root(dir)
	if err != nil {
		return err
	}
	switch cmd {
	case "init", "sync":
		unlock, err := mirror.Lock(root)
		if err != nil {
			return err
		}
		defer unlock()
		r, err := mirror.Open(root, cmd == "init")
		if err != nil {
			return err
		}
		sync := r.Sync
		if cmd == "init" {
			sync = r.Rebuild
		}
		n, err := sync()
		if err != nil {
			return err
		}
		fmt.Printf("%d file(s) updated\n", n)
		for _, rel := range r.Restored {
			fmt.Println("merged from mirror:", rel)
		}
		for _, w := range r.Warnings {
			fmt.Println("warning:", w)
		}
		status(r, false)
	case "status":
		r, err := mirror.Open(root, false)
		if err != nil {
			return err
		}
		status(r, true)
	case "verify":
		r, err := mirror.Open(root, false)
		if err != nil {
			return err
		}
		bad := r.Verify()
		for _, b := range bad {
			fmt.Println(b)
		}
		if len(bad) > 0 {
			return fmt.Errorf("%d file(s) out of step; run `laconic sync`", len(bad))
		}
		fmt.Printf("%d file(s) verified\n", len(r.Files))
	default:
		if cmd != "" {
			fmt.Fprintf(os.Stderr, "laconic: unknown command %q\n", cmd)
		}
		flag.Usage()
		os.Exit(2)
	}
	return nil
}

func status(r *mirror.Repo, list bool) {
	var mirrored, pass, orig, min int
	for _, rel := range r.Sorted() {
		e := r.Files[rel]
		if e.Status == mirror.Mirrored {
			mirrored++
			orig += e.OrigBytes
			min += e.MinBytes
		} else {
			pass++
			if list {
				fmt.Printf("  unchanged: %s (%s)\n", rel, e.Reason)
			}
		}
	}
	fmt.Printf("mirrored: %d file(s), %d -> %d bytes", mirrored, orig, min)
	if orig > 0 {
		fmt.Printf(" (-%.1f%%)", 100*float64(orig-min)/float64(orig))
	}
	fmt.Printf("\nserved unchanged: %d file(s)\n", pass)
}
