package hook

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/stgleb/laconic/internal/mirror"
)

// What an agent has been told.
//
// A Read of a source file comes with a note: where the copy is, and that it
// counts as read. An agent needs that once for a file. Sent with every Read
// it cost some 60 tokens each time, as much as the function an agent read a
// few lines for. So it is kept track of, for each conversation and each
// agent in it: a subagent has a context of its own, and has not seen what
// the agent that started it was told.
//
// The record is a file per agent under .laconic/told, a path to a line.

// toldAge is how long a record is kept. A conversation that is taken up
// again after that is told once more.
const toldAge = 7 * 24 * time.Hour

func toldDir(root string) string { return filepath.Join(root, mirror.Dir, "told") }

// fileName makes a name for a file out of an id that Claude Code gave.
func fileName(id string) string {
	name := strings.Map(func(r rune) rune {
		if r == '-' || r == '_' || '0' <= r && r <= '9' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' {
			return r
		}
		return '_'
	}, id)
	if len(name) > 100 {
		name = name[:100]
	}
	return name
}

// told reports whether the agent this event is from has been told of the
// copy of rel in this conversation, and takes note that it is now. An event
// that does not say which conversation it is from has never been told.
func told(root string, ev event, rel string) bool {
	if ev.Session == "" {
		return false
	}
	path := filepath.Join(toldDir(root), fileName(ev.Session))
	if ev.Agent != "" {
		path += "." + fileName(ev.Agent)
	}
	data, _ := os.ReadFile(path)
	for _, line := range strings.Split(string(data), "\n") {
		if line == rel {
			return true
		}
	}
	// Two calls at once may both find nothing and both tell: no harm.
	if os.MkdirAll(filepath.Dir(path), 0o755) == nil {
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			f.WriteString(rel + "\n")
			f.Close()
		}
	}
	return false
}

// forget drops what the agents of a conversation were told, and the records
// of conversations long over.
func forget(root, session string) {
	entries, _ := os.ReadDir(toldDir(root))
	name := fileName(session)
	for _, e := range entries {
		path := filepath.Join(toldDir(root), e.Name())
		if session != "" && (e.Name() == name || strings.HasPrefix(e.Name(), name+".")) {
			os.Remove(path)
		} else if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > toldAge {
			os.Remove(path)
		}
	}
}
