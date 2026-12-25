# Architecture

Laconic has three parts: a plugin contract, one plugin per language, and a
mirror that applies plugins to a repository. A small CLI sits on top, and a
Claude Code plugin calls the CLI from its hooks.

```
cmd/laconic        CLI: init, sync, status, verify, hook
internal/mirror    walks the repo, owns .laconic/, decides which side is stale
internal/hook      answers Claude Code hook events
plugin             the Plugin interface, the registry, the restore-table format
plugins/golang     the Go plugin: minify, restore, merge, short names
claude             the Claude Code plugin: manifest, hooks, binary fetcher
.claude-plugin     the marketplace file that offers the plugin
.github/workflows  the release build of the binaries the plugin fetches
e2e                end-to-end tests against this repo's own source
bench              benchmark against three outside projects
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
   - where the scanner had inserted a semicolon, unless `)` or `}`
     follows: a line break between top-level declarations and between the
     entries of a top-level `import`, `const`, `var` or `type` group, and
     `;` anywhere else;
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

To know where the top level is, Minify keeps the stack of brackets that
are open at each token. A semicolon is written as a line break when the
stack is empty, or holds only the `(` of a top-level group.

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
   statement boundaries.
4. Write the edited tokens. Between two that were neighbours in the original,
   write the original gap. So code the edit did not touch comes back exactly.
5. At the edges of an edit, a comment stays with the token it belongs to: the
   rest of a token's line is that token's, the lines above a token are the
   next token's. Deleting a function takes its doc comment along and leaves
   the next function's alone. A blank line that was there is kept. When
   new tokens follow a token on its line, the comment that ended the line is
   held back and written after them: `x := 1 // one` edited to `x := 3`
   keeps `// one`.
6. New tokens are written as typed. If the original was gofmt-formatted, gofmt
   runs over the result and only has work to do around the edit. If it was
   not, nothing is reformatted: a `;` between new statements becomes a line
   break at the indentation in force, except inside a `for`, `if` or `switch`
   header. A new `func`, `type`, `var` or `const` at the top level gets a
   blank line above it, or above the comment written over it.
7. The result must format (first case) or scan and parse (second case), or
   Merge fails and the edit is rejected.
8. With names in the table, the declarations of the result are compared
   with those of the original (`taken`). A name that has a short form may
   not be declared as something it was not: a second time at package level,
   as a method or field if it was none, as a parameter or variable if it
   was none. Such an edit most likely took a short form for a free name, and
   it is rejected with a message that says which. Another variable under a
   name that is one already, `err` for example, passes.

Merging an unedited copy returns the original unchanged; the tests check
this across the standard library.

## The mirror

On disk:

```
laconic.json               enabled plugins and settings (committed)
.laconic/
  .gitignore               "*", so the folder ignores itself
  state.json               one entry per source file
  format                   what the copies were made with: see Sync
  lock                     held by the one process working on the mirror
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

Rebuilding means: minify, restore, compare with the original, and either
write copy and table or mark the file `passthrough`. The table being
replaced is handed to `Minify` as `prev` if it is intact. If Merge fails,
the original is not touched and the copy is saved under `rejected/`.

`init` rebuilds every copy from nothing, with no `prev`, even when nothing
changed. `Sync` does the same by itself when `.laconic/format` does not say
what it would write there: the minifier's format number, the plugins and
the settings. So a mirror made by an older build, or before `laconic.json`
changed, is never served as it is.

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
claude/hooks/hooks.json             three events, each: scripts/laconic hook <event>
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
SessionStart              sync; tell the agent how files are served
PreToolUse   Read         sync; point a read of the whole file at its copy
PreToolUse   Write        refuse it for a file that is served as a copy
PostToolUse  Edit, Write  of a copy: merge it into the original, or say why not
                          of an original: rebuild its copy
PostToolUse  Glob         take .laconic/ out of the result
```

What each one answers, in Claude Code's hook JSON. No output means "carry
on unchanged", which is the answer for every file laconic does not mirror.

```
SessionStart         hookSpecificOutput.additionalContext
                       how files are served, where the copies are
PreToolUse Read      hookSpecificOutput.updatedInput
                       the call's input with file_path set to the copy
                     hookSpecificOutput.additionalContext
                       the copy's path, and that it counts as read
PreToolUse Write     hookSpecificOutput.permissionDecision "deny"
                     hookSpecificOutput.permissionDecisionReason
                       edit the copy at this path instead
PostToolUse Edit,    hookSpecificOutput.additionalContext
            Write      "Applied to <file>." or "Created <file>."
                     or decision "block" with reason
                       the change was not applied, and why
PostToolUse Glob     hookSpecificOutput.updatedToolOutput
                       the result without .laconic/ entries, counts lowered
```

A `Glob` whose pattern or path names `.laconic` is left alone: the mirror
is what was asked for.

Two kinds of `Read` are left alone, and so see the real file:

- **A `Read` with `offset` or `limit` above zero.** The agent took those
  numbers from `Grep`, the compiler or a test, where they count lines of
  the real file; in the copy they point somewhere else or past the end.
  The first run on a real project lost five calls to that. A range that
  takes in the whole file is treated the same: an agent that asks for one
  wants the file as it is.
- **A file whose copy is larger than 40 KiB** (`maxWhole`). `Read` gives
  out at most 50,000 tokens by Claude Code's own estimate, about 1.9 bytes
  to a token for compact Go: a 91 KB copy came back whole and a 184 KB one
  as "lines 1-223 of 504", to be paged by the copy's line numbers. The
  limit is set well under what was seen to work. `Write` over such a file
  is not refused, since the agent saw it whole.

After an `Edit` of the real file, which both of these lead to, the copy is
made again.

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
  and the note sent with each `Read` gives its path.
- Replacing what `Read` returned, with a `PostToolUse` hook, leaves the
  original as the file that was read. An `Edit` with the copy's text then
  fails, because that text is not in the original.

Two designs were tried and dropped for these reasons: redirecting both
`Read` and `Edit` to the copy, and replacing the output of `Read` while
translating the strings of `Edit`.

### Other points

- A hook does nothing outside a git work tree, in a repository with no file
  a plugin handles, or with `LACONIC_OFF` set. The root is asked of git and
  not guessed, so a stray Go file in a home folder sets nothing up.
- The project is `CLAUDE_PROJECT_DIR`, or the event's `cwd` without it. The
  CLI's `-C` flag has no say in a hook.
- A redirected `Read` carries no permission decision, so the user's own
  rules still decide whether it runs.
- Every `Read` of a source file syncs first, so the copy served is never
  older than the original. A `Read` of any other file does not sync: it
  costs a process start, a `git rev-parse` and a read of `state.json`.
- A file written at a copy's path that has no original becomes one, through
  `Adopt`.
- An edit that `Sync` rejects is reported with `decision: block`, which
  shows the reason to the agent. By then the copy is rebuilt from the
  original.
- A failing hook exits 1, which Claude Code treats as "carry on": a broken
  laconic never blocks a tool call.

## Tests

- `plugin`: the table format, with and without names, and damaged tables.
- `plugins/golang`: exact minified output for spacing, directives, cgo and
  unformatted input; a build of the minified copy of a cgo file in each
  layout the cgo tool reads a preamble from; merge cases (change, insert, delete with and without
  comments, added comments, unformatted originals); short names (what is
  chosen, what is kept from an earlier table, edits through short forms,
  rejected edits); and a run over every Go file under `GOROOT/src`, with and
  without short names, checking exact restore, an unchanged syntax tree, an
  identity merge, and that a copy made again with its own table is the same.
- `internal/mirror`: sync in every row of the table above, lost tables,
  deletions, and the same with short names on; a rebuild after the format
  or the settings changed; the lock.
- `internal/hook`: each event with input as Claude Code sends it, in a
  temporary git repository.
- `e2e`: builds the binary and runs it on a copy of this repository. It
  checks that every one of our files is mirrored without comments, that the
  minified copy builds, vets and passes its own unit tests in place of the
  originals, that edits travel both ways, and that short names make the
  mirror smaller and carry an edit back under the real name. It also runs
  the hook command, checks that the plugin's files agree with each other,
  and runs the fetcher script against a release folder on disk, with a
  right and a wrong checksum.

Not in the test suite: an agent. The plugin was run by hand in headless
Claude Code sessions; README.md says on what.

The `ci` workflow runs the suite on every push, the unit tests in one job
and `e2e` in another, and a third job that is too large for the suite: it
clones the official Go repository at a release, and `bench/gotree.sh`
mirrors it and builds Go from the mirror copies, every command included.
`bench/README.md` has what that found when it was first run.

## Known limits

- **The agent integration is lightly tried.** Three models, one small
  project and one real one, one version of Claude Code. It leans on hook
  behaviour that is observed, not documented: when `Edit` checks its
  input, and that a redirected `Read` counts for the copy.
- **Only whole-file reads are served compact.** Ranges of lines, `Grep`
  and shell commands such as `cat` and `sed` see the real file, and that
  is how agents were seen to work on large files. No hook can change what
  a shell command reads. One model in three runs also read the real lines
  of a small file it had just been given compact, by asking for a range
  or with `Grep`, and edited the real file.
- **The copy's path shows.** Prompts, diffs and the agent's own messages
  name `.laconic/mirror/...`, and permission rules written for source paths
  do not apply to it.
- **The fetcher needs a release.** The plugin's script downloads the version
  named in `claude/.claude-plugin/plugin.json`; a version whose tag is not
  pushed and built gives it nothing to fetch and `go install` nothing to
  build.
- **Token savings as Claude counts them are measured for reading only.**
  Sessions that read files of Go's tree whole used 33% to 34% fewer tokens
  through the plugin, on three models; the figures for the whole tree in
  `bench/README.md` are carried over from 31 files by two ratios. What a
  whole task saves was not measured: in the sessions on fzf a task done by
  ranges and `Grep` cost the same with and without the plugin. The three
  projects in `bench/` are counted with an OpenAI tokenizer; on Go's tree
  that tokenizer put the saving twelve points above what Claude counted.
- **Large files hold much of a tree's tokens, and are served as they
  are.** In Go's tree the 183 files whose copy is over 40 KiB are 3% of the
  files and 47% of the tokens. Reading every file once takes 17% fewer
  tokens through the plugin, and would take 30% fewer if every copy could
  be served.
- **Each hook call looks at the whole tree** for files that changed. That
  is 0.02 s in a project of a hundred files and 0.5 s in Go's 11,516,
  on every `Read` of a Go file.
- **A copy is not the file where Go source is read as data.** A program
  that embeds a `.go` file and reads its comments, as the vet analyzers do
  with `doc.go`, or a test that checks its own line numbers, behaves
  differently built from mirror copies. In use nothing is built from them:
  it matters to the checks that put the mirror in place of the originals.
- **A long function is a long line.** A line of a mirror copy is a whole
  top-level declaration; in the `bench/` projects the longest is 47 KB and
  13% to 41% of mirror bytes sit on lines longer than 2,000 bytes. Copies
  above 40 KiB are not served, so no line the agent gets is longer than
  that.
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
- **The lock is local.** It keeps laconic's own processes apart. An editor
  or a formatter can still change an original while a merge is being
  written.
- **Windows line endings** are not supported.
