# Architecture

Laconic has three parts: a plugin contract, one plugin per language, and a
mirror that applies plugins to a repository. A small CLI sits on top, and a
Claude Code plugin calls the CLI from its hooks.

```
cmd/laconic        CLI: init, sync, status, verify, hook, textconv
internal/mirror    walks the repo, owns .laconic/, decides which side is stale
internal/hook      answers Claude Code hook events
plugin             the Plugin interface, the registry, the restore-table format
plugins/golang     the Go plugin: minify, restore, merge, short names
claude             the Claude Code plugin: manifest, hooks, binary fetcher
.claude-plugin     the marketplace file that offers the plugin
.github/workflows  the release build of the binaries the plugin fetches
e2e                end-to-end tests against this repo's own source
bench              benchmarks: outside projects, Go's own tree, an agent's calls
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
	Minify(src, prev []byte, opt Options) (min, table []byte, err error)
	Restore(min, table []byte) ([]byte, error)     // exact, unedited copies
	Merge(orig, edited, table []byte) ([]byte, error) // edited copies
}
```

`prev` is the table of the copy being replaced, or nil; what it records is
kept, so a copy changes only where its original did. `Options` carries the
settings of `laconic.json`, today only `ShortNames`. `Merge` gets the table
that was made together with the copy that was edited.

A plugin can also be a `Formatter`:

```go
type Formatter interface {
	Format(src []byte) ([]byte, error)
}
```

`Format` lays out source that was written without care for layout. The
mirror calls it for a new file an agent wrote in the compact style, before
that file becomes an original. The Go plugin runs gofmt.

And a `Retabler`:

```go
type Retabler interface {
	Retable(min, src, prev []byte) (table []byte, err error)
}
```

`Retable` returns the table that turns `min` into `src` when `min` is not
what `Minify` would write: a copy as an agent edited it, laid out by hand
and with comments. It fails unless the two hold the same code. With it the
mirror can leave an edited copy alone; see [Sync](#sync).

A `Liner`:

```go
type Liner interface {
	Lines(src, min []byte, lines []int) ([]int, error)
}
```

`Lines` says on which line of a copy the code of a line of the original
is. The copy may be in any layout, as long as the two hold the same code.
With it the hooks tell an agent where a place is that a compiler or a test
names; see [Lines of the real file](#lines-of-the-real-file).

And `Patterned`:

```go
type Patterned interface {
	Patterns() []string
}
```

`Patterns` names the files a plugin takes, `*.go`, for a tool that is told
in patterns which files are meant. The hooks hand them to git; see
[Git's filter](#gits-filter).

An `Outliner`:

```go
type Outliner interface {
	Outline(min []byte) ([]Decl, error)
}

type Decl struct {
	First, Last int    // the lines it begins and ends on
	Head        string // on one line: a function without its body
	Inner       bool   // a part of the declaration before it
}
```

`Outline` says what a copy declares and where each declaration begins and
ends. The hooks number a search match that begins a declaration with both
lines, and open a long file as the list of its declarations; see
[Events](#events). The Go plugin parses the copy, which is Go in any
layout, and lists the package clause, every declaration of the file, and,
for a function of more than 60 lines, the cases of three lines or more of
the switches in its body or in a loop there: an interpreter's loop is one
function of hundreds of lines, and one entry for it says nothing of where
to read. Places are the copy's own, whatever a `//line` comment says.

And a `Searcher`:

```go
type Searcher interface {
	SearchPattern(pattern string) string
}
```

`SearchPattern` returns the regular expression that finds in a copy what
`pattern` finds in the file. The Go plugin makes spaces optional: a space,
a tab and `\s`, written plainly or after a backslash, may be absent, and
"one or more" of them becomes "any number". A character class is left as
written, and so is a space that may already be absent or is counted.
`func \(d \*T\) f` becomes `func ?\(d ?\*T\) ?f`, which matches
`func(d*T)f` in the copy and the line of the file alike.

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

After the splices a table can hold names: pairs of a short form and the
identifier it stands for, each string with its length in front. `ApplyTable`
skips them and `TableNames` reads them. A table without names is the same
bytes as before names existed.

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
   - a line break where the scanner had inserted a semicolon, unless `)`
     or `}` follows: a statement, a declaration and an entry of a group
     each get a line;
   - a line break after a `{` whose line ended there in the source, unless
     `}` follows: the body of a block starts a line, and what was written
     on one line stays on one;
   - a line break after a comma, where the line has reached 160 bytes
     (`wrap`): a long list of values has no statement end to break at;
   - one space where the two tokens would otherwise scan as something else
     (`a - -b`, `x < -y`, `return nil`), and between `import` and `"C"`;
   - nothing otherwise.
4. For each pair, if the separator differs from what stood between the two
   tokens in the source, record a splice holding the source bytes.
5. Check the result: it must scan to the same tokens apart from semicolons,
   and must parse if the source parses. Otherwise Minify fails and the file
   is served unchanged.

String and raw-string literals are copied byte for byte, line breaks
included.

So a copy has a line to a statement: about half the lines of its file.
The tools an agent reads with go by lines. `Grep` shows the lines that
match, and `Read` takes a part of a file as a count of lines and puts a
number in front of each. Copies have been laid out three ways.
`bench/calls.py` counts what an agent's calls cost, and was run on the
last two:

- **One line to a declaration**, as copies were at first. A whole read is
  cheapest, but a function is one line, however long: a part of it cannot
  be read, a search shows the whole of it for one match or, as Claude
  Code's `Grep` does above 500 columns, nothing at all, and a line past
  what `Read` gives out in one call cannot be read in any way.
- **Lines filled to 160 bytes**, broken where a statement ends, as in
  version 0.2.0. Every match brought 160 bytes along: a search cost 1.9
  times the same search of the real files, and a call for 50 lines
  returned 3.4 times what 50 lines of the file are.
- **A line to a statement**, as now. A search costs 12% to 22% less than
  on the real files. A call for 50 lines returns 13% to 19% more than 50
  lines of the file, and half as many calls read the file. A whole read
  saves 33%, where filled lines saved 37% to 39%: there are three times
  the line numbers.

A break in place of a semicolon costs nothing; one after a `{` or a comma
costs a byte. A copy that kept every line of its file, with only
indentation and comments gone, was tried on chi as well: its searches cost
what these do, and a whole read saved 22%.

What is still packed is a list of values. A table written an entry to a
line comes out in lines of 160 bytes, and a call for some lines of it
returns several times what the same lines of the file would.

A change to what Minify writes must raise `format` in `internal/mirror`.
That number is part of the stamp `Sync` compares, and is what makes
existing mirrors rebuild.

### Directives

These comments are kept, each on its own line:

- `//go:...`, `//export`, `//extern`, `// +build`, when the comment starts its
  line;
- `//line`, when it starts in column one, which is where the compiler honours
  it;
- the cgo preamble: any comment directly above `import "C"`, above a `"C"`
  entry of an import group, or above a group whose only entry is `"C"`, with
  no blank line between;
- the `// Output:` comment of an example test, to the end of its comment
  group, because `go test` reads the expected output from it.

`/*line ...*/` is kept in place. A blank line is kept after a build
constraint, which needs it.

The cgo tool works on the text of a file, not on its syntax tree, and two
rules are there for it alone. `import "C"` keeps its space: the tool writes
`_ "unsafe"` where `"C"` stood, and `import_ "unsafe"` is not Go. And a kept
comment that had a blank line between it and the next kept comment, or the
next `import`, keeps that blank line: every comment that touches
`import "C"` is compiled as C, so a `//go:generate` line that stood apart
from the preamble has to stay apart.

Everything else is an ordinary comment and goes to the table, including
`//nolint` and `// Code generated ... DO NOT EDIT.`

### Short names

With `"shortNames": true`, `assign` (`names.go`) chooses identifiers that
the copy writes in a shorter form.

- **Which.** A spelling the file declares: function, method, type, field,
  interface method, constant, variable, parameter, result, receiver, type
  parameter, label. `decls` collects them from the syntax tree, so a file
  that does not parse gets no new short forms. Never `_`, a predeclared
  identifier, the package name or an import name.
- **Spellings, not objects.** Every identifier token with a chosen spelling
  is rewritten, whatever it refers to. The pairing is one to one within the
  file, so no type information is needed and the way back is a lookup.
- **Order.** Most uses in the file first; ties go to the longer name, then
  alphabetically.
- **Short forms.** `a`-`z` for unexported names and `A`-`Z` for exported
  ones, then a letter and one or two of `[a-z0-9]`. Never a keyword, a
  predeclared identifier, a spelling the file uses, or one side of an
  earlier pair.
- **It must pay.** `uses*(len(long)-len(short)) > 2*(len(long)+len(short)+2)`:
  the saving is twice the bytes of the entry `short=long`. Counted in
  tokens on this repository, twice did better than once (2.2% against 1.7%
  fewer); with no entry to pay for it would be 7.3%.

The copy starts with one line, `//laconic:names a=total B=Config`, listing
the short forms it uses. It is for the reader; nothing reads it back.

The pairs are stored in the restore table, and they are permanent:

- A new copy of the file keeps every pair of `prev`, also when the name has
  left the file. A short form never comes to mean something else, so what a
  reader learned from an earlier copy stays true.
- A name without a pair is treated as above and takes the next free form.
- A name the file gains that is already somebody's short form gets a pair
  of its own, even if that makes it longer, so the copy stays unambiguous.
- Only `laconic init` starts over, by passing no `prev`.

Restoring is still splicing. Each rewritten identifier adds a splice that
holds its real spelling, and the first line is a splice that drops it.

### Merge

Merge takes the original, an edited mirror copy, and the copy's table. If
the table records names, the names line is cut from the copy first and every
identifier that is a short form is replaced by its name; one typed in full
is left as it is. The steps below then see real names only.

1. Scan both. Take the content tokens of each: no semicolons, and for the
   original no ordinary comments. What lies between two content tokens is a
   gap. In the original a gap holds spacing, line breaks and comments.
2. Line the two token sequences up with a longest common subsequence, after
   trimming the common start and end.
3. Settle ambiguous alignments. Removing `func B() {...}` in front of
   `func C` can equally be read as removing `B() {...} func`. Each run of
   removed or added tokens is moved to the reading whose ends fall on line or
   statement boundaries. One reading cannot be reached by moving a run:
   `if a {...}; if n, h := f()` for `if _, h := f()` pairs the old `if`
   with the new statement's, because the common start is paired first, and
   the `n` in the way stops the run from moving. So the pairing of the
   token next to a run is moved to the same token inside the run when the
   tokens in between are whole statements. Otherwise the comment above the
   old statement goes to the new one, and is lost when that is taken out
   again.
4. Write the edited tokens. Between two that were neighbours in the original,
   write the original gap. So code the edit did not touch comes back exactly.
5. At the edges of an edit, a comment stays with the token it belongs to: the
   rest of a token's line is that token's, the lines above a token are the
   next token's. Deleting a function takes its doc comment along and leaves
   the next function's alone. A blank line that was there is kept. When
   new tokens follow a token on its line, the comment that ended the line is
   held back and written after them: `x := 1 // one` edited to `x := 3`
   keeps `// one`.
6. New tokens are written as typed, and gofmt then lays them out. If the
   original was gofmt-formatted, gofmt runs over the result and only has
   work to do around the edit. If it was not, gofmt is not run over the
   file, which would change lines the edit never touched: it lays out the
   lines of the edit and no others, as
   [Files gofmt would change](#files-gofmt-would-change) describes. For
   the case that this cannot be done, the edit is first written so that it
   can stay as typed: a line break or a `;` between new statements becomes
   a line break at the indentation of the line before, and a `;` inside a
   `for`, `if` or `switch` header stays. A new `func`, `type`, `var` or
   `const` at the top level gets a blank line above it, or above the
   comment written over it.
7. Comments the copy showed are the agent's to change. The table says
   which those are: the comments of the original that lie outside
   everything the table puts back. For a minified copy that is the
   directives. A copy that was [kept as an agent wrote it](#sync) shows the
   agent's comments as well, and `Retable` leaves them out of its table by
   pairing the comments copy and original have between the same two
   tokens. In step 1 a shown comment is a content token like any other.
   One that is still in the copy lines up with itself and is not added a
   second time; one that is gone or reads differently was taken out or
   reworded, and the original follows. Without a table the copy is taken
   for a minified one.
8. Comments the copy did not show are never the agent's to remove by
   touching a comment. Hidden lines above a shown comment that was taken
   out pass to the token that follows. A hidden comment that ended a line
   where the agent typed a line comment of its own gets the next line to
   itself, since written after it, it would become part of it. A comment
   typed right above a token joins the hidden comment already above that
   token, with no blank line between.
9. The result must format (first case) or scan (second case), and in both
   it must parse as a Go file if the original did, or Merge fails and the
   edit is rejected. gofmt does not see to the second: `go/format` takes a
   list of declarations or of statements for source as well, and no text
   at all. A copy that was emptied, or lost its package clause, used to
   empty its original, or leave it no Go file.
10. With names in the table, the declarations of the result are compared
   with those of the original (`taken`). A name that has a short form may
   not be declared as something it was not: a second time at package level,
   as a method or field if it was none, as a parameter or variable if it
   was none. Such an edit most likely took a short form for a free name, and
   it is rejected with a message that says which. Another variable under a
   name that is one already, `err` for example, passes.

Merging an unedited copy returns the original unchanged; the tests check
this across the standard library.

#### Files gofmt would change

gofmt formats a file whole, and a file that gofmt would change anywhere is
not laconic's to format: an edit of one line would come back with every
line changed that gofmt lays out otherwise. It takes little for a file to
be one of these. One comment is enough, `//range(start, stop)` above a
function, to which gofmt has given a space since Go 1.19; so is a
`// +build` line without its `//go:build`. Up to version 0.3.0 an edit of
such a file was left as it was typed into the copy: compact, on lines of
their own at the indentation of the line before, which after an opening
brace is one step short. The line after the edit lost its indentation
too.

`laid` (`layout.go`) lays out the edit and nothing else:

1. gofmt formats two texts, the original and the result of step 6. Both
   are now in gofmt's layout, so where they differ, line by line, is the
   edit: the lines it adds as gofmt writes them, with lines around them
   that gofmt lines up or indents anew because of it.
2. The lines of the formatted original are paired with the lines of the
   original itself. Two lines pair if they are the same but for spaces and
   tabs. Where gofmt joined, split, dropped or reworded lines there are no
   pairs: a stretch of one text stands for a stretch of the other.
3. The original is written again. A line the edit keeps is written as the
   original has it, byte for byte. Lines the edit adds come from gofmt's
   text and go after the line before them. A line the edit changes or
   takes out is left out. A stretch without pairs is written as the
   original has it when the edit only passes by; when the edit reaches
   into it, gofmt's lines stand for all of it.
4. gofmt must make of the result exactly what it made of the result of
   step 6. If it does not, that result is kept, as typed.

Lines are paired along a shortest edit script (`pair`, Myers' algorithm).
Its memory grows with the square of the number of lines that differ, and
past 2,000 of them it gives up; the edit then stays as typed as well.

What the edit adds is in gofmt's layout whatever the file looks like. In a
file indented with spaces the new lines are indented with tabs.

## The mirror

On disk:

```
laconic.json               enabled plugins and settings (committed)
.laconic/
  .gitignore               "*", so the folder ignores itself
  state.json               one entry per source file
  format                   what the copies were made with: see Sync
  lock                     held by the one process working on the mirror
  mirror/<same path>.lc    the minified copy
  mirror/.ignore           "!*": lets a search that names the mirror in
  map/<same path>.map      its restore table
  rejected/<same path>.lc  mirror edits that were not applied
  told/<conversation>      the files an agent was told the copy of
  gitattributes            the files git shows in compact form, and
  filtered/<conversation>  that it does, in that session: see Git's filter
```

The folder name starts with a dot on purpose: the Go tool skips such
directories, so `go build ./...` and `go test ./...` never see the copies.

The ending of a copy's name (`CopyExt`) is for the tools that do not skip
them. gofmt goes by the name alone: `gofmt -w .` takes every file that ends
in `.go`, in any folder. Named as their files are, as copies were, all of
them were laid out anew by that one command, and the agent's next `Edit`
looked for text that was gone from the file. A search finds the copies by
the ending too, and shows them without it; see [Events](#events).

A search tool that honours `.gitignore`, as ripgrep does, skips the folder
too, also when it is told to search `mirror/`: the `*` one level up still
applies. `mirror/.ignore` allows the copies again. It only counts for a
search that starts in the mirror; one that starts at the repository's root
is turned away at `.laconic/` and never reads it.

Each `state.json` entry records the plugin, the status (`mirrored`, or
`passthrough` with a reason), the SHA-256 of the original, of the mirror copy
and of the table as of the last sync, both sizes, and `loose` for a copy
that was kept as an edit left it.

Files are listed with `git ls-files -co --exclude-standard`, so ignored files
are skipped; outside git the tree is walked directly.

### Sync

For each file a plugin matches, `Sync` compares the current hashes with the
recorded ones.

```
original changed?   copy edited?   action
no                  no             nothing, unless the table is gone: rebuild
yes                 no             rebuild copy and table from the original
no                  yes            Merge the copy into the original, rebuild
yes                 yes            keep the original, save the copy under
                                   rejected/, warn, rebuild
```

An edited copy whose table is missing or altered is not merged: the table
says which names the copy shortened. It is saved under `rejected/` like any
other edit that cannot be applied.

With `KeepEdits` set, as the hooks set it during a session, "rebuild" in
the second and third row is tried last. If the copy still holds the code of
the original, token for token, it is left as it is, byte for byte, and only
its table is written again, by the plugin's `Retable`; the entry is marked
`loose`. That is the case after a merge, and after an original was merely
laid out anew by a formatter. The reason is the agent: it goes on editing
the text it wrote, and Claude Code looks for that text in the file before
any hook is asked. A copy put back in minified form under its hands made
the next `Edit` fail with "string not found", once in every session
measured. Without `KeepEdits`, when a new conversation starts and in
`laconic sync`, loose copies are minified again. A session also starts
when a conversation is resumed or forked, and once more after it is
compacted. Such a conversation still holds the text it wrote, and edits
by it: for those starts the hook sets `KeepEdits` too, and the copies
stay. A rejected edit always rebuilds.

The same holds for a file the agent has just written whole, which it knows
as it wrote it. If the file is new to the mirror and was written at its
own path (`Written`, set by the hook after a `Write`), or was made from a
copy by `Adopt`, its copy is the text as written, marked `loose`, until
the next conversation.

Rebuilding means: minify, restore, compare with the original, and either
write copy and table or mark the file `passthrough`. The table being
replaced is handed to `Minify` as `prev` if it is intact. If Merge fails,
the original is not touched and the copy is saved under `rejected/`.

`init` rebuilds every copy from nothing, with no `prev`, even when nothing
changed. `Sync` does the same by itself when `.laconic/format` does not say
what it would write there: the minifier's format number, the plugins and
the settings. So a mirror made by an older build, or before `laconic.json`
changed, is never served as it is. Copies that an older build named as
their files are get the ending first (`takeOver`), so that an edit of one
that was not synced yet is still found and merged; whatever else is left in
`mirror/` without the ending is removed.

`laconic.json` is optional. There are three ways to open a repository:

```
Open(root, true)    init: writes laconic.json if there is none
Open(root, false)   sync, status, verify: needs laconic.json or a mirror
                    that is set up already; otherwise "run laconic init"
OpenDefault(root)   the hooks: never fails for want of either, writes nothing
```

Without the file the defaults apply: every registered plugin, short names
off. `HasSources` tells the hooks whether a repository has anything to
mirror, so that one without Go files gets no `.laconic/` at all.

Besides `Restored` and `Warnings`, `Sync` fills `Rejected`: for each edited
copy that was not applied, the reason. The hooks pass it to the agent.

`Adopt(rel)` makes an original of a copy that has none. If
`mirror/x/b.go` exists, `x/b.go` does not, and state has no entry for it,
the copy's content is formatted by the plugin's `Format` and written to
`x/b.go`. The next `Sync` then sees a new original and makes its copy.

`Lock` makes `.laconic/lock` as a directory, which only one process can do,
and removes it when the work is done. `init`, `sync` and every hook that
syncs hold it. A waiter polls, and takes over a lock older than two minutes,
left by a process that died.

All writes go through a temporary file and a rename.

### Verify

`Verify` reports every file whose original no longer matches its recorded
hash, and every mirrored file whose copy and table do not restore to the
original.

## The Claude Code plugin

### Files

```
.claude-plugin/marketplace.json     offers one plugin, "laconic", at ./claude
claude/.claude-plugin/plugin.json   name, version, hosts the script reaches
claude/hooks/hooks.json             four events, each: scripts/laconic hook <event>
claude/scripts/laconic              POSIX sh: finds or fetches the binary, runs it
.github/workflows/release.yml       builds the binaries; publishes them when run by hand or on a v* tag
```

The plugin holds no logic. `internal/hook` does the work, inside the same
binary as the CLI: `laconic hook <event>` reads the event from standard
input and writes the answer to standard output.

The script is in `scripts/`, not `bin/`: nothing needs `laconic` on the
agent's PATH, and claude.ai refuses plugins that have a `bin/` folder.

### Install and the binary

Installing copies `claude/` into Claude Code's plugin cache, and only that
folder. The Go source does not come along, so the script has to get a
binary from elsewhere. In order:

1. `LACONIC_BIN`, if set, is run as it is.
2. `~/.cache/laconic/laconic-<version>` (under `XDG_CACHE_HOME` if set), if
   it exists.
3. `curl` fetches `laconic_<os>_<arch>` from the GitHub release
   `v<version>`, or from `LACONIC_RELEASES`. Its SHA-256 must be the one in
   the release's `checksums.txt`; then it is moved into the cache.
4. `go install github.com/stgleb/laconic/cmd/laconic@v<version>` into a
   temporary `GOBIN`, then into the cache.
5. Failing all that, the script exits 0, so no tool call is held up. For
   `session-start` it first prints a `systemMessage` that says the plugin
   is inactive.

`<version>` is written in the script and in `plugin.json`, and the release
is the git tag `v<version>`. Three things keep them in step: an e2e test
compares the two files, the release workflow refuses a tag that differs
from either, and a binary is cached under its version, so a plugin update
fetches the build that belongs to it.

The release workflow runs the short tests, builds for Linux and macOS on
amd64 and arm64 with `CGO_ENABLED=0` and writes `checksums.txt`. On a push
to `main` it stops there. Run by hand, or on a pushed tag, it publishes all
five files as the GitHub release of the version in the two files, and makes
the tag if it is missing. It will not add files to a release that has some.

`hooks.json` gives `SessionStart` 300 seconds, because the first one may
download or build, and the tool hooks 60.

### Events

```
SessionStart              sync; loose copies are made compact again, unless
                          the conversation goes on (resume, fork, compact);
                          make laconic git's filter for the session's shell;
                          tell the agent how files are served
PreToolUse   Read         sync; point it at the copy, whole or in part; a
                          long file read with no limit, at its outline
PreToolUse   Write        sync; point it at the copy
PreToolUse   Edit         sync; point it at the copy if the copy holds the
                          text to replace, refuse it otherwise. For an
                          Edit that names the copy: sync, and no more
PreToolUse   Grep         sync; point a search that reaches source files
                          at the mirror, with a pattern made for the copies
PreToolUse   Bash         refuse a command that prints or writes an original
PostToolUse  Edit, Write  merge the copy into the original and say that it
                          is there, or why not; a new file's copy is the
                          file as written
PostToolUse  Grep         show mirror paths as the files' own, each once;
                          number a match that begins a declaration
                          first..last
PostToolUse  Glob         take .laconic/ out of the result
PostToolUse  Bash         take lines that name .laconic/ out of the output;
                          give the copy's line for the places it names
PostToolUseFailure  Bash  the same lines, for a command that failed
```

The rule behind the table: the agent never gets the text of an original
and never writes one. laconic does both, in `Sync`.

What each one answers, in Claude Code's hook JSON. No output means "carry
on unchanged", which is the answer for every file laconic does not mirror.

```
SessionStart         hookSpecificOutput.additionalContext
                       how files are served, where the copies are
                     and, added to the file CLAUDE_ENV_FILE names,
                       the settings that make laconic git's filter
PreToolUse Read,     hookSpecificOutput.updatedInput
           Write,      the call's input with file_path set to the copy
           Edit      Read only, once for a file in a conversation:
                     hookSpecificOutput.additionalContext
                       one line: the copy's path, for changes, and
                       that it needs no second Read
                     Read of a long file with no limit:
                       file_path set to the file's outline, and
                       additionalContext that says so and names the copy
                     Edit only, text not in the copy:
                       permissionDecision "deny", with the copy's path
PreToolUse Grep      hookSpecificOutput.updatedInput
                       the call's input with path set to the mirror,
                       glob set for the copies' names, no type, and
                       pattern as the plugin gives it for copies
                     hookSpecificOutput.additionalContext
                       the other files that hold a match, if any
PreToolUse Bash      hookSpecificOutput.permissionDecision "deny"
                     hookSpecificOutput.permissionDecisionReason
                       which file, and to use Read, Grep or Edit
PostToolUse Edit,    additionalContext "<file> is updated.", for a
            Write      change that reached the real file
                     or decision "block" with reason
                       the change was not applied, and why
                     or additionalContext "created <file>."
PostToolUse Grep     hookSpecificOutput.updatedToolOutput
                       the result with .laconic/mirror/ and the copies'
                       ending cut from paths; lines of content under
                       their file's path, numbered first..last where a
                       declaration begins
PostToolUse Glob     hookSpecificOutput.updatedToolOutput
                       the result without .laconic/ entries, counts lowered
PostToolUse Bash     hookSpecificOutput.updatedToolOutput
                       stdout without the lines that name .laconic/
                     hookSpecificOutput.additionalContext
                       the copy's line for each place the output names
PostToolUseFailure   hookSpecificOutput.additionalContext
            Bash       the same, for a command that failed
```

A `Glob`, a `Grep` or a shell command that names `.laconic` itself is left
alone: the mirror is what was asked for, and it holds compact text.

**Read.** Every `Read` of a mirrored file gets the copy: whole, with
`offset` and `limit`, and whatever its size. A copy too large for one call
comes in pages of its own lines, which are the lines the agent asks for
next. Earlier versions gave lines of the real file for a range, because
line numbers from `Grep` were the real file's; now `Grep` reads the copies
too and the numbers agree.

The first `Read` of a file in a conversation comes with a line that says
where its copy is, and that the copy counts as read. It is said once.
Sent with every `Read`, as it was, it cost some 60 tokens each time, what
six lines of code cost.
`.laconic/told/` has a file for each conversation, and for each subagent
in it, which has a context of its own; a line in it is a file that was
named. The record goes when the conversation starts anew or is compacted,
since the context that held the line may be gone, and after a week.

A long file read with no limit opens as its outline. A `Read` without
`limit`, from the first line, of a file whose copy has more than 300 lines
is pointed at `.laconic/outline/<path>.txt`, which the hook writes then
from the plugin's `Outline` of the copy: a line for each declaration,
`first..last: heading`, and one indented by a space for each case listed
of a long function. The note with it names the copy and says to read on
with `offset` and `limit`; such a `Read` gets the copy as before. The
outline is a file because a `Read` can be pointed at another file and not
be given other text. It is not served where it would not be much shorter
than the copy, under half its size: a file of many short functions is as
long as the list of them. An agent opens a file to find its way in it. In
the sessions that were measured, files read whole were seven in ten of the
tokens that reading took, and the fix a session was for touched a function
or two.

**Grep.** The search is sent to the mirror if it can reach a source file:
its path is one, or a folder with source files that pass its `glob` and
`type`. The mirror holds no other files. For a search that could match
those too, such as one without a glob, the hook looks through them itself
(files up to 1 MB, 64 MB in all, Go's regular expressions) and names the
ones with a match in a note; the agent searches them by path if it wants
the lines. The result's paths are rewritten to the files' own, so what the
agent sees names one tree. Line numbers are the copy's, and
`Read` with that `offset` gives that line.

The search runs with the pattern that the plugins of the copies in reach
give for it (`Searcher`). An agent writes `func \(d \*T\) f` for the
code it knows; in a copy, which has none of gofmt's spaces, that found
nothing, without a word, and the agent read 440 lines to find the
function. The files that are not copies are looked through with the
pattern as it was written.

Lines of content are laid out by file: the path once, on a line of its
own, then `12:text` for a match and `12-text` for a line around one, as
`rg --heading` prints them. The search tool begins every line with the
path, which was a fifth of what searches returned. A match on the first
line of a declaration of more than one line is numbered `12..40:`, from
the plugin's `Outline` of that copy, so that the agent can ask for just
those lines. Without it an agent asks for a guess, 200 lines or 400, or
for 40 lines after the match; and since a line of a copy holds about twice
the code of a line of the file, a guess in lines takes in twice the code.
For the same reason lines asked for after each match and not before it
(`-A` alone) stop at the last line of such a declaration. A count and a
list of files are left as they are.

A copy's name has an ending, so the filters of a search are rewritten for
the mirror. Each pattern of `glob` is given a second time with the ending.
`type` is dropped: ripgrep knows a type by the name's ending, and the
mirror holds source files only. A pattern with a folder in it, `cmd/*.go`,
is matched by ripgrep from the folder it was started in, not from the one
it searches, and found nothing in the mirror. It gets `**/` in front, which
finds it there, and may take in a folder of that name further down.

**Bash.** `shell.go` takes the command line apart: quotes, `;`, `&&`,
pipes, `$( )`, redirections, here-documents, `cd`. It refuses

- `cat`, `head`, `tail`, `sed`, `awk`, `nl`, `less`, `diff` and the like on
  a mirrored file, also by a pattern such as `*.go`;
- `grep`, `rg`, `git grep` that would print lines of mirrored files, by
  name or by searching a folder; with `-l`, `-c` or `-q`, on other files,
  or reading a pipe, they pass;
- `git diff`, `git show`, `git log -p`, `git blame` that cover mirrored
  files, in a session without [git's filter](#gits-filter); with `--stat`,
  `--name-only` and the like, or limited to other files, they pass. With
  the filter they pass too, unless `--no-textconv`, `--binary` or
  `--no-index` leaves it out;
- `git show <commit>:<file>` and `git show :<file>`, `git log -L`, `git
  stash show -p`, `git annotate` and `git cat-file` on a mirrored file,
  which print the real text with or without the filter;
- with the filter, a diff of mirrored files that is sent to a file, by
  the shell or by `--output`: it would be of compact text, which applies
  to nothing;
- `gofmt` without `-l` or `-w`, which prints the file;
- `>`, `>>` and `tee` onto a mirrored file.

Building, testing, vetting, formatting in place, `git status`, `git add`,
`rm`, `mv` and everything else pass. This is a fence, not a wall: a script
that opens the file itself, a variable in place of the name, `xargs`, a
copy made with `cp` and read under another name all get through. The
commands are refused and not rewritten to read the copy, because a
rewritten command no longer matches the user's permission rules.

### Why the agent edits the copy

The agent reads a file by its real path and edits the copy by the copy's
path. That split is forced by how Claude Code checks an `Edit`, as observed
in version 2.1.358:

- The `Edit` tool checks the call as the model wrote it before any hook
  runs: `old_string` must be in the file (seen with every model tried), and
  the file must have been read (seen with Haiku 4.5). A hook that rewrites
  the path or the strings comes too late, since the agent's `old_string` is
  text of the copy and is not in the original.
- A `Read` whose path a hook rewrote counts as a read of the rewritten
  path. So after a redirected `Read` the copy is what the agent may edit,
  and the note sent with the first `Read` of a file gives its path.
- Replacing what `Read` returned, with a `PostToolUse` hook, leaves the
  original as the file that was read. An `Edit` with the copy's text then
  fails, because that text is not in the original.

Two designs were tried and dropped for these reasons: redirecting both
`Read` and `Edit` to the copy, and replacing the output of `Read` while
translating the strings of `Edit`.

So an `Edit` that names the real file reaches a hook only if its
`old_string` happens to be in the real file as well. The hook then sends
it to the copy if the copy holds that text exactly once, or anywhere with
`replace_all`, and refuses it with the copy's path otherwise. An `Edit`
whose text is in the copy only is turned down by Claude Code itself, with
"String to replace not found", and no hook hears of it: neither
`PreToolUse` nor `PostToolUseFailure` runs. That is why the first `Read`
of a file says where the copy is.

A `Write` is checked for less, and one that names the real file is sent to
the copy unseen. The merge then keeps the comments of the code that did
not change.

The same check is why an edited copy is [kept as written](#sync): the
second `Edit` of a file is checked against the copy on disk, and the agent
writes it from the text of its first.

An `Edit` that names the copy is synced for before it runs. The original
may have changed since the agent read the copy: a formatter ran, a
generator, the user's editor. Without the sync, the merge after the `Edit`
finds both sides changed, keeps the original, and has the agent read the
file and make its change again. Synced first, the copy is up to date:
left as the agent wrote it if the other change was one of layout, as a
formatter's is, and made anew from the original if code changed. The edit
then lands beside the other change. If the text it replaces is no longer
there, it fails with "String to replace not found", which is true. A
`Write` of the copy is not synced for. It puts a whole file in place of the
copy, from what the agent knew, and would take the other change out again
unseen; left as it is, the merge turns it down and says so.

### Git's filter

A diff is how an agent looks over what it did. git prints the real text of
a file, so `git diff` on source files was refused, and the agent read the
copies of the files it had changed again: 3.5 times the tokens of the diff
over forty commits of chi, and 20 times over forty of fzf, whose files are
larger. Now git is told to show source files through `laconic textconv
<file>`, which prints a file as `Minify` writes it. The diff is of compact
text, the form the agent reads, and takes 0.73 and 0.85 times the tokens
of the plain one.

The filter is set for the shell commands of the session and for nothing
else. Claude Code gives a `SessionStart` hook a file, `CLAUDE_ENV_FILE`,
and runs what is in it before every shell command. The hook adds a block
to it that sets, through `GIT_CONFIG_COUNT`, `GIT_CONFIG_KEY_<n>` and
`GIT_CONFIG_VALUE_<n>`:

```
diff.laconic.textconv    '<the laconic binary>' -C '<repository>' textconv
core.attributesFile      <repository>/.laconic/gitattributes
```

`.laconic/gitattributes` says `*.go diff=laconic`, from the patterns of the
plugins that are `Patterned`. Nothing is written to the repository's
config or the user's, and git in the user's own terminal shows what it
always did. The block counts on from a `GIT_CONFIG_COUNT` that is set
already, and is added once: a session starts again after a compaction,
with the same file.

Three things can stand in the way.

- `core.attributesFile` names one file, and the user may have one. Theirs,
  by that setting or at `~/.config/git/attributes`, is copied into
  `.laconic/gitattributes` in front of laconic's lines.
- What a repository's own `.gitattributes` say goes before that file. So
  `git check-attr diff` is asked about every mirrored file. A driver named
  there, as in `*.go diff=golang`, is given the same `textconv`. A file
  that comes out with no driver, by `-diff`, `binary` or a bare `diff`,
  cannot be reached by a filter: then none is set.
- A session may give the hook no `CLAUDE_ENV_FILE`. Then none is set
  either.

The filter is in the environment of one session. A file under
`.laconic/filtered/`, named for the session, says that its start set the
filter. The shell guard reads the one of the session a command is from,
and lets `git diff`, `git show`, `git log -p` and `git blame` through:
those git shows through a `textconv`, as tried with git 2.43. `git show
<commit>:<file>`, `git show :<file>`, `git stash show -p` and `git log -L`
it does not, and they stay refused. A session without the filter, or one
whose start went wrong, has no such file; its agent is told to use `git
diff --stat` and `Read`, as before.

The file of attributes holds wherever the session's shell runs git: in
another repository too, and in another work tree of this one, whose files
the agent reads as they are. git runs a filter at the top of the work tree
it is showing. So the filter is told which repository it is for, with
`-C`, and anywhere else it prints a file as it is.

A diff of compact text applies to no file. One that is sent to a file,
by `git diff > change.patch` or `--output`, is refused, with the ways to
keep a change: a commit, a stash, `git format-patch`, which never uses a
filter. And the compact form has no comments: where only a comment
changed, the diff is empty, while `git status` has the file. The note at
the start of a session says so.

### Lines of the real file

A compiler, a test and a stack trace name a place by the line of the real
file: `mux.go:203`. The agent has the copy, where that code is on another
line, and had to search for it by a name: one more call for every place.

What a shell command printed is looked through for `path:line`. A path
counts if it is a mirrored file: written in full, from the folder the
command ran in, from the repository's root, or by the end of its path
when one file ends so, which is how `go test` names a file. The plugin's
`Lines` then finds the line in the copy as it is at that moment, minified
or as the agent left it: the first token on that line of the original, or
after it, is looked up in the copy. The agent gets one line with the
output:

```
laconic: in the compact copies mux.go:203 is line 76, tree.go:41 is line 12.
```

It names the first ten places. For a command that passed, the
`PostToolUse` hook adds it. For one that failed, which is the build or the
test run with something to look at, `PostToolUseFailure` does: that hook
cannot change what the command printed, but it can add to it. The mirror
is synced first, since the command may have changed the files it names.

### Other points

- A hook does nothing outside a git work tree, in a repository with no file
  a plugin handles, or with `LACONIC_OFF` set. The root is asked of git and
  not guessed, so a stray Go file in a home folder sets nothing up.
- The project is `CLAUDE_PROJECT_DIR`, or the event's `cwd` without it. The
  CLI's `-C` flag has no say in a hook.
- A redirected call carries no permission decision, so the user's own
  rules still decide whether it runs.
- Every `Read`, `Edit`, `Write` and `Grep` of source files syncs first, so
  the copy served is never older than the original. A call on any other
  file does not sync, and neither does a shell command: they cost a
  process start, a `git rev-parse` and, for `Bash`, a read of `state.json`
  when the command runs a program the guard knows. After a shell command
  there is a sync only if its output names a line of a source file.
- Output of a shell command that fails cannot be changed: Claude Code runs
  `PostToolUseFailure` for it, which can add a note and no more. Lines
  that name `.laconic/` stay in such output.
- A file written at a copy's path that has no original becomes one, through
  `Adopt`.
- An edit that `Sync` rejects is reported with `decision: block`, which
  shows the reason to the agent. By then the copy is rebuilt from the
  original.
- A failing hook exits 1, which Claude Code treats as "carry on": a broken
  laconic never blocks a tool call. A panic would exit with 2, which does
  block, and shows the agent a stack: `Run` turns it into an error. A
  plugin that panics while a copy is being kept makes `Sync` rebuild that
  copy and carry on, since the original is written by then and the state
  has to follow. Both were learned from a session in which `Retable`
  failed: every later call reported a change as not applied that was, and
  the agent wrote programs to check the files behind the plugin's back.

## Tests

- `plugin`: the table format, with and without names, and damaged tables.
- `plugins/golang`: exact minified output for spacing, directives, cgo and
  unformatted input; a build of the minified copy of a cgo file in each
  layout the cgo tool reads a preamble from; where a copy's lines break;
  merge cases (change, insert, delete with and without comments, added
  comments, comments of a kept copy); edits of files gofmt would change,
  beside the lines it would change and in them, each compared with the
  same edit of the formatted file; the pairing of lines against a longest
  common subsequence; the table for
  an edited copy; the line of a copy for a line of its file; short names
  (what is chosen, what is kept from an earlier table, edits through short
  forms, rejected edits); and a run over every Go file under `GOROOT/src`,
  with and without short names, checking exact restore, an unchanged
  syntax tree, an identity merge, and that a copy made again with its own
  table is the same. The outline of a copy: one of each kind of
  declaration, the cases of a long function, a copy as an agent wrote it,
  one with a `//line` comment, and over every file of that run what any
  outline must hold. A search pattern for copies: what becomes of each
  kind of space, and that it finds in a copy what the pattern finds in the
  file.
- `internal/mirror`: sync in every row of the table above, lost tables,
  deletions, and the same with short names on; copies kept as edited, and
  made compact again; a rebuild after the format or the settings changed;
  a `gofmt -w` over the whole tree, which must leave the copies alone; a
  mirror whose copies are named the old way; the lock.
- `internal/hook`: each event with input as Claude Code sends it, in a
  temporary git repository: reads whole, in part and of large files,
  edits and writes by either path, searches by path, glob and type, and
  about a hundred shell commands that must be refused or let through,
  with git's filter and without. A conversation that is resumed or
  compacted keeps its copies; an `Edit` of a copy whose original changed
  lands; the copy is named once to an agent, and again to a subagent.
  Git's filter is set up and read back by git itself, beside settings and
  attributes that were there before, and is known to the guard for the
  session that has it and no other. The output of a build and of a test
  comes with the copy's lines. A search runs with the pattern for copies,
  and its lines are laid out by file, with the lines a declaration spans
  and with lines after a match cut at its end. A long file opens as its
  outline by either path, a part of it as the copy, and a file of short
  functions as itself. A change that reached its file is confirmed.
- `e2e`: builds the binary and runs it on a copy of this repository. It
  checks that every one of our files is mirrored without comments, that the
  minified copy builds, vets and passes its own unit tests in place of the
  originals, that edits travel both ways, and that short names make the
  mirror smaller and carry an edit back under the real name. It also runs
  the hook command, the outline of a long file and the layout of a search
  with it, checks that the plugin's files agree with each other,
  and runs the fetcher script against a release folder on disk, with a
  right and a wrong checksum. And it starts a session with a file for its
  environment and has git, in a shell that ran that file, print a change:
  the diff must be of compact text, from a binary at a path with a space
  and a quote in it, and of the real text in another repository and in
  another work tree.

Not in the test suite: an agent. The plugin was run by hand in headless
Claude Code sessions, and its hooks in sessions that fix real bugs;
README.md says on what, and [bench/README.md](bench/README.md#real-sessions)
what those took.

The `ci` workflow runs the suite on every push, the unit tests in one job
and `e2e` in another, and a third job that is too large for the suite: it
clones the official Go repository at a release, and `bench/gotree.sh`
mirrors it and builds Go from the mirror copies, every command included.
`bench/README.md` has what that found when it was first run.

## Known limits

- **The agent integration is lightly tried.** Three models, one small
  project and one real one, one version of Claude Code. It leans on hook
  behaviour that is observed, not documented: when `Edit` checks its
  input, and that a redirected `Read` counts for the copy. Version 0.3.0
  leans on three more things, which are documented and were not seen in a
  session: that the shell commands of a session run what `CLAUDE_ENV_FILE`
  holds, that `SessionStart` says how the session came about (`source`),
  and that `PostToolUseFailure` can add to what the agent is shown.
- **An agent still reads by guess inside a function.** A search says where
  a declaration ends only for a match on its first line. For a match
  further in, the agent asks for a window of lines, and a line of a copy
  holds about twice the code: in the sessions with this version six such
  reads were more than half of what was read.
- **An agent seldom asks for an outline.** In the 32 sessions of bug fixes
  run with it or its trial, no agent asked for a long file with no limit:
  told of outlines and of matches numbered first..last, each went by
  search and by range.
  In four more that were told to open a long file first, each read the
  outline, then the lines it needed, and made its fix. What outlines save
  in sessions that are told nothing is not known.
- **A pattern is adapted for spaces only.** One that depends on a line
  break, on indentation of a given width or on a comment finds in the
  copies what is there: one statement to a line, and no comments.
- **The shell guard sees the plain cases only.** A command that names a
  program and a source file is refused; a script that opens the file, a
  name held in a variable, `xargs`, or a copy read under another name is
  not. No hook can change what a program reads.
- **Comments are out of the agent's sight.** It cannot read a doc comment
  to learn what a function is for, and it cannot bring one up to date when
  it changes the code under it. A comment it writes above a declaration
  goes in above the one already there. Its own comments it sees, for the
  rest of the session, and can reword or remove.
- **Compilers and tests give lines of the real file.** The numbers in
  the output are left as they are, and a note gives the copy's line for
  the first ten places. For a place past those, or in output that the
  agent reads from a file, it has to find the code by a name, with `Grep`.
- **A diff is of compact text only where git's filter could be set.** That
  takes the session's environment file, and source files that git shows by
  a driver. Elsewhere `git diff` on source files is refused, since it
  prints the real text; `git diff --stat` and a `Read` of the copy take its
  place. `git stash show -p` and `git show <commit>:<file>` are refused
  everywhere.
- **A diff of compact text is no patch.** Sent to a file it is refused,
  but one that is piped into `git apply` or `tee` is not seen, and fails
  where it is applied.
- **A diff of compact text has no comments.** A change to a comment alone
  shows as no change, and a comment the agent wrote is in its copy and in
  the real file but not in the diff.
- **With short names on, git's diff has the real names.** git hands the
  filter one file at a time, without the table that says which short form
  a name has, so the diff spells names out where the copy shortens them.
- **The filter is the session's, not the agent's alone.** Every shell
  command of the session gets it, so a script the agent runs that calls
  `git diff` sees compact text too.
- **A search of every file takes two calls** when other files than source
  match: the first gives the source lines and names the other files.
- **The copy's path shows.** Prompts, diffs and the agent's own messages
  name `.laconic/mirror/....lc`, and permission rules written for source
  paths do not apply to it.
- **The fetcher needs a release.** The plugin's script downloads the version
  named in `claude/.claude-plugin/plugin.json`; a version whose tag is not
  pushed and built gives it nothing to fetch and `go install` nothing to
  build.
- **Token savings as Claude counts them are measured for reading only,
  and for earlier copies.** Sessions that read files of Go's tree whole
  used 33% to 34% fewer tokens through the plugin, on three models, with
  the copies of versions 0.1 and 0.2; the figures for the whole tree in
  `bench/README.md` are carried over from 31 files by two ratios. What a
  whole task saves was not measured: in the sessions on fzf a task done by
  ranges and `Grep` cost the same with and without the plugin. Everything
  counted for the copies of version 0.3.0, and all of `bench/calls.py`, is
  by an OpenAI tokenizer; on Go's tree that tokenizer put the saving
  twelve points above what Claude counted.
- **Each hook call looks at the whole tree** for files that changed. That
  is 0.02 s in a project of a hundred files and 0.5 s in Go's 11,516,
  on every `Read`, `Edit`, `Write` and `Grep` of source files.
- **A copy is not the file where Go source is read as data.** A program
  that embeds a `.go` file and reads its comments, as the vet analyzers do
  with `doc.go`, or a test that checks its own line numbers, behaves
  differently built from mirror copies. In use nothing is built from them:
  it matters to the checks that put the mirror in place of the originals.
- **A line can still be long.** A statement has a line, and a list of
  values is broken after a comma at about 160 bytes. A long string, or a
  long expression with no comma, stays on one line.
- **Small files gain nothing.** The copy of a file of a few lines, with
  the line that names it, is no smaller than the file: 15 of chi's 91
  files and 13 of fzf's 92 cost as much or more to read. Serving those as
  they are was left out: a search would still show them by the lines of
  their copies.
- **A kept copy is less compact.** Text an agent typed stays in the copy
  as typed, with its spacing and comments, until the next conversation
  starts.
- **Short names give up a check.** A name is short only in the file that
  declares it, so such copies do not compile, and the test that builds and
  runs the mirror in place of the originals covers copies without them.
- **Short names can put an odd name into the original.** A short form used
  for a new variable is accepted when its name is a variable already, and
  the new variable then carries that name. A short form mentioned in a
  comment or string the agent types is copied as typed.
- **Tables are large.** A table holds everything removed, so `.laconic/` is
  roughly as big as the source tree; with short names it also holds the
  real spelling of every identifier that was rewritten.
- **Merge alignment is quadratic** in the size of the edited region and
  gives up above about 16 million token pairs, treating the whole region as
  rewritten; comments inside it are then lost.
- **A very large edit of a file gofmt would change stays as typed.** Past
  2,000 lines that differ, the lines of the edit are not picked out of
  gofmt's text: the new code is compact and barely indented, and the line
  after it loses its indentation, as with every edit of such a file
  before. The code is right; `gofmt -w` on the file sets it straight.
- **The lock is local.** It keeps laconic's own processes apart. An editor
  or a formatter can still change an original while a merge is being
  written.
- **Windows line endings** are not supported.
