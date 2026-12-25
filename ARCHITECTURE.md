# Architecture

Laconic has three parts: a plugin contract, one plugin per language, and a
mirror that applies plugins to a repository. A small CLI sits on top.

```
cmd/laconic        CLI: init, sync, status, verify
internal/mirror    walks the repo, owns .laconic/, decides which side is stale
plugin             the Plugin interface, the registry, the restore-table format
plugins/golang     the Go plugin: minify, restore, merge
e2e                end-to-end tests against this repo's own source
```

Only the standard library is used.

## The core idea: minified text plus a restore table

A minified copy leaves things out. Whatever it leaves out is written to a
restore table, so that

> `Restore(Minify(src)) == src`, byte for byte, for every mirrored file.

The mirror checks this for each file when it builds the copy. Restoring is
splicing: no parser and no formatter is involved, so it works the same for
files in any formatting.

Editing is a separate problem. An edited copy no longer fits its table, so it
is merged into the original instead (see Merge below).

## Plugins

```go
type Plugin interface {
	Name() string                                  // "go", as in laconic.json
	Match(rel string) bool                         // does it handle the path?
	Minify(src []byte) (min, table []byte, err error)
	Restore(min, table []byte) ([]byte, error)     // exact, unedited copies
	Merge(orig, edited []byte) ([]byte, error)     // edited copies
}
```

Plugins are compiled into the binary and add themselves to the registry from
an `init` function, the way `database/sql` drivers do. `cmd/laconic` pulls one
in with a blank import. Which plugins run in a repository is decided by
`laconic.json`.

### The restore table

The format is shared by all plugins (`plugin/table.go`). A table is an
ordered list of splices:

```
(offset in the minified text, bytes to drop there, original bytes to put there)
```

Encoded as varints: the count, then for each splice the distance from the end
of the previous one, the number of bytes to drop, the length of the insert,
and the insert itself. `ApplyTable` walks the list once and fails if the table
does not fit the text.

## The Go plugin

### Minify

Minify works on tokens from `go/scanner`, never on text, so it does not look
inside a string.

1. Scan the file, comments included, noting where the scanner inserted a
   semicolon by itself.
2. Decide which tokens are kept: everything except comments, plus the
   comments that are directives.
3. Write the kept tokens with a separator chosen per pair:
   - a line break around a directive;
   - `;` where the scanner had inserted a semicolon, unless `)` or `}`
     follows;
   - one space where the two tokens would otherwise scan as something else
     (`a - -b`, `x < -y`, `return nil`);
   - nothing otherwise.
4. For each pair, if the separator differs from what stood between the two
   tokens in the source, record a splice holding the source bytes.
5. Check the result: it must scan to the same tokens apart from semicolons,
   and must parse if the source parses. Otherwise Minify fails and the file
   is served unchanged.

String and raw-string literals are copied byte for byte, line breaks
included.

### Directives

These comments are kept, each on its own line:

- `//go:...`, `//export`, `//extern`, `// +build`, when the comment starts its
  line;
- `//line`, when it starts in column one, which is where the compiler honours
  it;
- any comment directly above `import "C"` with no blank line between: the cgo
  preamble;
- the `// Output:` comment of an example test, to the end of its comment
  group, because `go test` reads the expected output from it.

`/*line ...*/` is kept in place. A blank line is kept after a build
constraint, which needs it.

Everything else is an ordinary comment and goes to the table, including
`//nolint` and `// Code generated ... DO NOT EDIT.`

### Merge

Merge takes the original and an edited mirror copy.

1. Scan both. Take the content tokens of each: no semicolons, and for the
   original no ordinary comments. What lies between two content tokens is a
   gap. In the original a gap holds spacing, line breaks and comments.
2. Line the two token sequences up with a longest common subsequence, after
   trimming the common start and end.
3. Settle ambiguous alignments. Removing `func B() {...}` in front of
   `func C` can equally be read as removing `B() {...} func`. Each run of
   removed or added tokens is moved to the reading whose ends fall on line or
   statement boundaries.
4. Write the edited tokens. Between two that were neighbours in the original,
   write the original gap. So code the edit did not touch comes back exactly.
5. At the edges of an edit, a comment stays with the token it belongs to: the
   rest of a token's line is that token's, the lines above a token are the
   next token's. Deleting a function takes its doc comment along and leaves
   the next function's alone. A blank line that was there is kept.
6. New tokens are written as typed. If the original was gofmt-formatted, gofmt
   runs over the result and only has work to do around the edit. If it was
   not, nothing is reformatted: a `;` between new statements becomes a line
   break at the indentation in force, except inside a `for`, `if` or `switch`
   header.
7. The result must format (first case) or scan and parse (second case), or
   Merge fails and the edit is rejected.

Merging an unedited copy returns the original unchanged; the tests check
this across the standard library.

## The mirror

On disk:

```
laconic.json               enabled plugins (committed)
.laconic/
  .gitignore               "*", so the folder ignores itself
  state.json               one entry per source file
  mirror/<same path>       the minified copy
  map/<same path>.map      its restore table
  rejected/<same path>     mirror edits that were not applied
```

The folder name starts with a dot on purpose: the Go tool skips such
directories, so `go build ./...` and `go test ./...` never see the copies.

Each `state.json` entry records the plugin, the status (`mirrored`, or
`passthrough` with a reason), the SHA-256 of the original, of the mirror copy
and of the table as of the last sync, and both sizes.

Files are listed with `git ls-files -co --exclude-standard`, so ignored files
are skipped; outside git the tree is walked directly.

### Sync

For each file a plugin matches, `Sync` compares the current hashes with the
recorded ones. A missing or altered table counts as a changed mirror.

```
original changed?   mirror changed?   action
no                  no                nothing
yes                 no                rebuild copy and table from the original
no                  yes               Merge the copy into the original, rebuild
yes                 yes               keep the original, save the copy under
                                      rejected/, warn, rebuild
```

Rebuilding means: minify, restore, compare with the original, and either
write copy and table or mark the file `passthrough`. If Merge fails, the
original is not touched and the copy is saved under `rejected/`.

`init` rebuilds every copy even when nothing changed, which is what to run
after the minifier itself changes; state does not record a minifier version.

All writes go through a temporary file and a rename.

### Verify

`Verify` reports every file whose original no longer matches its recorded
hash, and every mirrored file whose copy and table do not restore to the
original.

## Tests

- `plugins/golang`: exact minified output for spacing, directives, cgo and
  unformatted input; merge cases (change, insert, delete with and without
  comments, added comments, unformatted originals); and a run over every Go
  file under `GOROOT/src` checking exact restore, an unchanged syntax tree,
  and an identity merge.
- `internal/mirror`: sync in every row of the table above, lost tables,
  deletions.
- `e2e`: builds the binary and runs it on a copy of this repository. It
  checks that every one of our files is mirrored without comments, that the
  minified copy builds, vets and passes its own unit tests in place of the
  originals, and that edits travel both ways.

## Known limits

- **Agent integration is not built.** The plan is Claude Code hooks that
  replace the output of `Read` with the minified text and merge `Edit`
  results back. The hook behavior this relies on has not been tested.
- **Token savings are unmeasured.** Savings are known in bytes only.
- **Tables are large.** A table holds everything removed, so `.laconic/` is
  roughly as big as the source tree.
- **Merge alignment is quadratic** in the size of the edited region and
  gives up above about 16 million token pairs, treating the whole region as
  rewritten; comments inside it are then lost.
- **Concurrency.** `state.json` is one file with no lock; two `sync` runs at
  once can lose each other's updates.
- **Windows line endings** are not supported.
