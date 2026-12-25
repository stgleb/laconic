# laconic

Laconic keeps a minified copy of a repository's source code, so an LLM coding
agent can read the compact copy instead of the original and spend fewer
tokens. Edits made to the compact copy are merged back into the real files,
which keep their comments and formatting.

Go is the first supported language. Other languages plug in behind one small
interface.

```go
// original
// Start brings the server up.
func (s *Server) Start(ctx context.Context) error {
	if err := s.init(ctx); err != nil {
		return fmt.Errorf("init: %w", err) // keep the cause
	}
	return nil
}
```

```go
// mirror copy
func(s*Server)Start(ctx context.Context)error{if err:=s.init(ctx);err!=nil{return fmt.Errorf("init: %w",err)};return nil}
```

What the mirror copy leaves out:

- indentation, and every space and line break the Go scanner does not need;
- comments.

What it keeps: all code, string literals untouched, and compiler directives
(`//go:build`, `//go:embed`, `//go:generate`, `//line`, `//export`, the cgo
block above `import "C"`, the `// Output:` of example tests, and the like),
each on a line of its own.

Everything left out is stored in a restore table next to the copy. The
original comes back from the two byte for byte, with no formatter involved.

## Status

Working today:

- `laconic init` builds the mirror for every Go file in a repository.
- `laconic sync` keeps the two sides in step, in both directions.
- `laconic verify` proves every mirror copy restores to its original.

Not built yet: the Claude Code hooks that serve the mirror to the agent
automatically. Until then an agent only benefits if it is pointed at
`.laconic/mirror/` by hand.

Measured so far: 39% fewer bytes across the Go standard library (7,339
files, every one restored exactly), 29% on this repository. Token savings
have not been measured.

Two things to know before relying on it:

- The agent does not see comments, so it loses whatever they explain.
- Line numbers in a mirror copy mean nothing; compiler and test output
  refers to lines of the original.

## Install

Requires Go 1.25 or later.

```sh
go install github.com/stgleb/laconic/cmd/laconic@latest
```

Or from a checkout:

```sh
go build -o laconic ./cmd/laconic
```

## Use

Run these from anywhere inside the repository, or pass `-C <dir>`.

```sh
laconic init      # write laconic.json, (re)build all of .laconic/mirror
laconic status    # what is mirrored, what is not and why, bytes saved
laconic sync      # after files changed on either side
laconic verify    # exit 1 if any pair is out of step
```

`init` creates two things:

- `laconic.json` at the repository root, listing the enabled plugins. Commit
  it.
- `.laconic/`, holding the mirror, the restore tables and the state. It
  ignores itself in git.

### What sync does

| What changed since the last sync | Result |
| --- | --- |
| The original | The mirror copy and its table are rebuilt. |
| The mirror copy | The edit is merged into the original. Code the edit did not touch keeps its comments and formatting exactly. |
| The mirror copy, and the result does not parse | The original is left alone, the copy is saved under `.laconic/rejected/`, and a warning is printed. |
| Both | The original wins. The mirror edit is saved under `.laconic/rejected/` with a warning. |
| The original was deleted | Its mirror copy and table are removed. |

How new code is laid out after a merge depends on the file. If the original
was gofmt-formatted, gofmt formats the result. If it was not, nothing is
reformatted: new statements go on lines of their own at the surrounding
indentation, written as the agent typed them.

A comment the agent writes in a mirror copy reaches the original, and is then
left out of the next mirror copy like any other comment.

### Files that are not mirrored

Only files the Go scanner rejects (an unterminated string, for example) and
files with Windows line endings. `laconic status` lists them with the reason.
Files that are not gofmt-formatted are mirrored like any other.

## Development

```sh
go test ./...          # everything; the standard-library run takes ~15 s
go test -short ./...   # quicker: only part of the standard library
go test ./e2e          # builds the binary and runs it on this repo's own code
```

This repository uses laconic on itself: `laconic.json` is checked in, and the
end-to-end tests build, vet and test the minified copy of our own source in
place of the originals.

See [ARCHITECTURE.md](ARCHITECTURE.md) for how it is put together.
