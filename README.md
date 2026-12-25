# laconic

Laconic keeps a whitespace-minified copy of a repository's source code, so an
LLM coding agent can read the compact copy instead of the original and spend
fewer tokens. Edits made to the compact copy are written back to the real
files in normal formatting.

Go is the first supported language. Other languages plug in behind one small
interface.

```go
// original
func (s *Server) Start(ctx context.Context) error {
	if err := s.init(ctx); err != nil {
		return fmt.Errorf("init: %w", err)
	}
	return nil
}
```

```go
// mirror copy
func(s*Server)Start(ctx context.Context)error{
if err:=s.init(ctx);err!=nil{
return fmt.Errorf("init: %w",err)
}
return nil
}
```

Line numbers are the same in both, so compiler errors and test failures point
at the right line in either copy.

## Status

Working today:

- `laconic init` builds the mirror for every Go file in a repository.
- `laconic sync` keeps the two sides in step, in both directions.
- `laconic verify` proves every mirror copy restores to its original.

Not built yet: the Claude Code hooks that serve the mirror to the agent
automatically. Until then an agent only benefits if it is pointed at
`.laconic/mirror/` by hand.

Measured so far, in bytes: 13.7% smaller across the Go standard library, 11%
on this repository. Token savings have not been measured and are likely lower
than byte savings.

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
laconic init      # write laconic.json, build .laconic/mirror
laconic status    # what is mirrored, what is not and why, bytes saved
laconic sync      # after files changed on either side
laconic verify    # exit 1 if any pair is out of step
```

`init` creates two things:

- `laconic.json` at the repository root, listing the enabled plugins. Commit
  it.
- `.laconic/`, holding the mirror and its state. It ignores itself in git.

### What sync does

| What changed since the last sync | Result |
| --- | --- |
| The original | The mirror copy is rebuilt from it. |
| The mirror copy | It is restored into the original with gofmt. |
| The mirror copy, and it no longer parses | The original is left alone, the copy is saved under `.laconic/rejected/`, and a warning is printed. |
| Both | The original wins. The mirror edit is discarded. |
| The original was deleted | Its mirror copy is removed. |

### Files that are not mirrored

A file gets a mirror copy only if minifying it and restoring it gives back
exactly the same bytes. Files that fail this are left out and listed by
`laconic status` with the reason. In practice these are files that are not
gofmt-formatted, files with Windows line endings, and files that do not
parse. Running `gofmt -w` on a file is usually enough to bring it in.

## Development

```sh
go test ./...          # everything; the standard-library run takes ~20 s
go test -short ./...   # quicker: only part of the standard library
go test ./e2e          # builds the binary and runs it on this repo's own code
```

This repository uses laconic on itself: `laconic.json` is checked in, and the
end-to-end tests build, vet and test the minified copy of our own source in
place of the originals.

See [ARCHITECTURE.md](ARCHITECTURE.md) for how it is put together.
