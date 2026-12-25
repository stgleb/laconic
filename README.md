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

Optionally a copy also writes the file's own names in a shorter form, the
most used ones shortest; see [Short names](#short-names).

## Status

Working today:

- `laconic init` builds the mirror for every Go file in a repository.
- `laconic sync` keeps the two sides in step, in both directions.
- `laconic verify` proves every mirror copy restores to its original.

Not built yet: the Claude Code hooks that serve the mirror to the agent
automatically. Until then an agent only benefits if it is pointed at
`.laconic/mirror/` by hand.

Measured so far:

- **Tokens**, as Claude Opus 5.6 counts them, on nine files of this
  repository: 22.5% fewer (25,135 to 19,481). With short names on, 24.2%
  fewer (19,061).
- **Bytes**: 39.0% fewer across the Go standard library (7,339 files, every
  one restored exactly) and 29.6% on those nine files. With short names on,
  43.7% and 35.2%.
- **Three outside projects** (gin, caddy, fzf; 632 files): 28% to 39% fewer
  bytes and, as OpenAI's `o200k_base` counts them, 26% to 36% fewer tokens.
  Every file restored exactly, and each project builds and passes `go vet`
  from its mirror. See [bench/README.md](bench/README.md).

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

- `laconic.json` at the repository root, listing the enabled plugins and
  settings. Commit it.
- `.laconic/`, holding the mirror, the restore tables and the state. It
  ignores itself in git.

### What sync does

| What changed since the last sync | Result |
| --- | --- |
| The original | The mirror copy and its table are rebuilt. |
| The mirror copy | The edit is merged into the original. Code the edit did not touch keeps its comments and formatting exactly. |
| The mirror copy, and the result does not parse | The original is left alone, the copy is saved under `.laconic/rejected/`, and a warning is printed. |
| The mirror copy, and its restore table is missing or changed | The same: without the table an edit cannot be read back. |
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

### Short names

Off by default. To turn it on, add `"shortNames": true` to `laconic.json`
and run `laconic init`:

```json
{
  "plugins": ["go"],
  "shortNames": true
}
```

A copy then writes the names its file declares in a shorter form, the most
used ones shortest, and says on its first line what each one stands for:

```go
//laconic:names A=Repo H=MirrorPath I=MapPath J=Entry M=Status N=Mirrored R=MirrorHash a=err c=rel f=table h=edited n=hash o=current ...
func(r*A)copyState(c string,e*J)(h,f[]byte,o bool){if e.M!=N{return nil,nil,true};min,a:=os.ReadFile(r.H(c));o=a==nil&&n(min)==e.R;if a==nil&&!o{h=min};if t,a:=os.ReadFile(r.I(c));a==nil&&n(t)==e.MapHash{f=t};return h,f,o&&f!=nil}
```

What gets a short form:

- Only names the file itself declares: functions, methods, types, fields,
  constants, variables, parameters, labels. Names from other files and from
  libraries stay as written (`os.ReadFile` above), and so do built-ins, the
  package name and import names.
- Only names used often enough. The bytes a short form saves must be twice
  what its entry on the first line costs, which is why `MapHash` above is
  still spelled out.
- Exported names get a capital letter, the others a small one.

A short form keeps its meaning in a file until the next `laconic init`. When
a copy is rebuilt, names keep the short forms they have and new names take
the next free ones. `init` ranks everything afresh, so copies read before it
have to be read again.

Editing a copy:

- On `sync` a short form is turned back into its name. A name typed in full
  works too.
- New names are kept as typed.
- An edit that uses a taken name for something else, such as a new variable
  named like one of the file's functions, is not applied. The copy is saved
  under `.laconic/rejected/` and the warning says which name.
- Another variable under a name that is a variable already, such as `err`,
  is accepted, also when it was typed as that name's short form.

What it costs:

- The copies are no longer Go that compiles, because a name is short only
  in the file that declares it.
- Comments and strings typed into a copy are taken as typed. A short form
  mentioned in one is not turned back.
- Compiler and test output uses the real names; the first line of the copy
  is where to look them up.
- The gain is small. On this repository the line of names uses up most of
  what the short forms save, and 2.2% fewer tokens are left.

## Development

```sh
go test ./...          # everything; the standard-library run takes ~30 s
go test -short ./...   # quicker: only part of the standard library
go test ./e2e          # builds the binary and runs it on this repo's own code
python3 bench/bench.py # runs it on gin, caddy and fzf; see bench/README.md
```

This repository uses laconic on itself: `laconic.json` is checked in, and the
end-to-end tests build, vet and test the minified copy of our own source in
place of the originals.

See [ARCHITECTURE.md](ARCHITECTURE.md) for how it is put together.
