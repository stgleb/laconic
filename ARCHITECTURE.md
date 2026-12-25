# Architecture

Laconic has three parts: a plugin contract, one plugin per language, and a
mirror that applies plugins to a repository. A small CLI sits on top.

```
cmd/laconic        CLI: init, sync, status, verify
internal/mirror    walks the repo, owns .laconic/, decides which side is stale
plugin             the Plugin interface and the registry
plugins/golang     the Go plugin: go/scanner to minify, go/format to restore
e2e                end-to-end tests against this repo's own source
```

Only the standard library is used.

## The core idea: the formatter is the inverse

A plugin has two operations:

- `Minify` removes whitespace the language does not need.
- `Restore` runs the language's standard formatter.

If a file is already in standard formatting, `Restore(Minify(src))` gives back
`src` exactly. That one property is what makes the scheme safe, and the mirror
checks it for every file rather than assuming it:

> A file is mirrored only if `Restore(Minify(src)) == src`, byte for byte.

Anything that fails the check is served unchanged. So a mirror copy never
stands for a file it cannot reproduce, and an edit to a mirror copy can be
turned back into a normally formatted file by running `Restore` on it.

This also means a new language needs a canonical formatter to fit in. Go has
gofmt; a JavaScript plugin would lean on Prettier in the same way.

## Plugins

```go
type Plugin interface {
	Name() string                        // "go", as written in laconic.json
	Match(rel string) bool               // does this plugin handle the path?
	Minify(src []byte) ([]byte, error)
	Restore(min []byte) ([]byte, error)
}
```

Plugins are compiled into the binary and add themselves to the registry from
an `init` function, the way `database/sql` drivers do. `cmd/laconic` pulls one
in with a blank import. Which plugins run in a given repository is decided by
`laconic.json`.

## The Go plugin

`Minify` works on tokens from `go/scanner`, not on text, so it never looks
inside a string or a comment.

1. Scan the file into tokens, dropping the semicolons the scanner inserts by
   itself.
2. For each token, record how many newlines came before it and its column.
3. Write the tokens back out with the same newlines, no indentation, and no
   space between tokens on a line unless one is needed.
4. Scan the output again and require the same token sequence. If it differs,
   `Minify` fails and the file is not mirrored.

**When a space is needed.** Two tokens need a space if joining them would
scan as something else: `a - -b`, `x < -y`, `a / *p`, `return nil`. Common
cases are decided by a fast rule; the rest by scanning the joined pair.

**What is kept byte for byte.** Every newline, including blank lines; every
comment; every string and raw-string literal. Keeping newlines keeps line
numbers, which matters because compiler and test output refers to them.

**Comments keep some indentation.** gofmt makes two decisions from a comment's
column:

- a comment before a `case` label is aligned with the label only if their
  columns are equal;
- an unindented comment directly above code is treated as a doc comment and
  reformatted.

Stripping all indentation changes both, and broke the round trip for about
12% of standard-library files. So a run of comment lines, and the code line
right after it, keep just enough leading tabs to preserve the order of their
columns, with column zero staying at zero. With that rule all 6,223
gofmt-clean files in the standard library round-trip.

`Restore` is `go/format.Source`.

Files with carriage returns are rejected by `Minify`, because the scanner
strips them and gofmt would not put them back.

## The mirror

On disk:

```
laconic.json               enabled plugins (committed)
.laconic/
  .gitignore               "*", so the folder ignores itself
  state.json               one entry per source file
  mirror/<same path>       the minified copy
  rejected/<same path>     mirror edits that could not be applied
```

The folder name starts with a dot on purpose: the Go tool skips such
directories, so `go build ./...` and `go test ./...` never see the copies.

Each `state.json` entry records the plugin, the status (`mirrored` or
`passthrough` with a reason), the SHA-256 of the original and of the mirror
copy as of the last sync, and both sizes.

Files are listed with `git ls-files -co --exclude-standard`, so ignored files
are skipped; outside git the tree is walked directly.

### Sync

For each file a plugin matches, `Sync` compares both current hashes with the
recorded ones:

```
original changed?   mirror changed?   action
no                  no                nothing
yes                 either            rebuild the mirror copy from the original
no                  yes               Restore the mirror copy into the original,
                                      then rebuild the mirror from the result
```

Rebuilding means: minify, restore, compare with the original, and either
write the mirror copy or mark the file `passthrough`.

If a changed mirror copy cannot be restored (it does not parse), the original
is not touched, the copy is saved under `.laconic/rejected/`, and the mirror
is rebuilt from the original.

The original is the source of truth. When both sides changed, the original
wins and the mirror edit is dropped without a saved copy; this is a known
gap.

All writes go through a temporary file and a rename.

### Verify

`Verify` reports every file whose original no longer matches its recorded
hash, and every mirrored file whose copy is missing or does not restore to
the original.

## Tests

- `plugins/golang`: golden output, the spacing edge cases, comment placement,
  and a round trip over the Go standard library that fails below 99%.
- `internal/mirror`: sync in both directions, damaged and rejected copies,
  deletions.
- `e2e`: builds the binary and runs it on a copy of this repository. It
  checks that every one of our files is mirrored, that the minified copy
  builds, vets and passes its own unit tests in place of the originals, and
  that the edit and sync cycle behaves as the table above says.

## What is not built

- **Agent integration.** The plan is Claude Code hooks: replace the output of
  `Read` on a mirrored file with its minified text, and translate `Edit`
  input from minified to formatted text so the real tool edits the real
  file. Neither exists yet, and the hook behavior this relies on has not been
  tested.
- **Token measurement.** Savings are known in bytes only.
- **Concurrency.** `state.json` is one file with no lock; two `sync` runs at
  once can lose each other's updates.
- **Other languages.**
