package hook

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/stgleb/laconic/internal/mirror"
	"github.com/stgleb/laconic/plugin"
)

// The outline of a long file.
//
// An agent opens a file to find its way in it, and a Read with no limit
// returns all of it. In the sessions that were measured, files read whole
// were seven in ten of the tokens that reading took, and the fix that the
// session was for touched a function or two. A Read of a long file with no
// limit is therefore answered with what the file declares and on which
// lines; the agent then reads those lines, which a Read with a limit gives
// it from the copy as before.
//
// The outline is a file of its own, under .laconic/outline, because a Read
// can be pointed at another file and not be given other text.

// outlineOver is the number of lines above which a compact copy is long.
// Below it a whole Read costs about what an outline and a second Read would.
// A copy that keeps the source's lines has about half as many lines again
// for the same code, and is long from outlineOverKept on.
const (
	outlineOver     = 300
	outlineOverKept = 450
)

func outlinePath(root, rel string) string {
	return filepath.Join(root, mirror.Dir, "outline", filepath.FromSlash(rel)) + ".txt"
}

// outline writes the outline of the copy of rel, if a Read of the whole
// copy is better answered with it, and returns its path and the note that
// goes with it. It returns nothing for a Read of a part, for a copy that is
// not long, and for one whose outline would not be much shorter: a file of
// many short functions is as long as the list of them.
func outline(root string, r *mirror.Repo, ev event, rel string) (path, note string) {
	if first, _ := ev.Input["offset"].(float64); first > 1 || positive(ev.Input, "limit") {
		return "", ""
	}
	e := r.Files[rel]
	if e == nil || e.Status != mirror.Mirrored {
		return "", ""
	}
	p, _ := plugin.Get(e.Plugin)
	o, ok := p.(plugin.Outliner)
	copy := r.MirrorPath(rel)
	min, err := os.ReadFile(copy)
	lines, over := bytes.Count(min, []byte("\n")), outlineOver
	if r.Options.KeepLines {
		over = outlineOverKept
	}
	if !ok || err != nil || lines <= over {
		return "", ""
	}
	decls, err := o.Outline(min)
	if err != nil {
		return "", ""
	}
	var b strings.Builder
	for _, d := range decls {
		if d.Inner {
			b.WriteByte(' ')
		}
		b.WriteString(strconv.Itoa(d.First))
		if d.Last > d.First {
			b.WriteString(".." + strconv.Itoa(d.Last))
		}
		b.WriteString(": " + d.Head + "\n")
	}
	if b.Len()*2 >= len(min) {
		return "", ""
	}
	path = outlinePath(root, rel)
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil || os.WriteFile(path, []byte(b.String()), 0o644) != nil {
		return "", ""
	}
	told(root, ev, rel) // this note names the copy
	return path, fmt.Sprintf("laconic: %s is long (%d lines), so this is its outline: the first and last line of each declaration, and its heading. "+
		"Read the lines you need with offset and limit, and Edit them in %s.", rel, lines, copy)
}
