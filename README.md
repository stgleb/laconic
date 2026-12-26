# laconic

> **Status, December 2026: no longer developed.** Laconic was built to save
> an agent's tokens. Measured in real sessions with Claude Sonnet 5.6, it
> does not save enough to tell: over three rounds of eight bug fixes the
> sessions added 5.2% fewer tokens with version 0.4.0 than without the
> plugin, and the same session run twice differs by more than that. Claude
> counts indentation and spaces at next to nothing, so a compact copy is a
> fifth smaller for it and not a third. And an agent reads so much text at
> a time, whatever the text holds: a denser copy gives it more code, not
> fewer tokens. Two parts did save, and neither needs a compact copy:
> search results laid out by file, and the outline of a long file.
> [bench/README.md](bench/README.md#real-sessions) has the measurements.
> Version 0.4.0 is the last release, and works as this page describes.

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
func(s*Server)Start(ctx context.Context)error{
if err:=s.init(ctx);err!=nil{
return fmt.Errorf("init: %w",err)}
return nil}
```

What the mirror copy leaves out:

- indentation, blank lines, and every space the Go scanner does not need;
- comments.

A statement has a line of its own, and the body of a block starts a new
line where it did in the source. So a search shows the statement it found,
not a function around it, and a part of a file can be read by its lines.
The line break that ends a statement costs the same as the `;` it stands
for. A long list of values is also broken after a comma, at about 160
bytes.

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
- A [Claude Code plugin](#use-with-claude-code) serves the mirror to the
  agent and merges its edits back, with nothing to run by hand.

Measured so far:

- **What a call returns**, in `o200k_base` tokens, with the text as `Read`,
  `Grep` and git give it, on [chi](https://github.com/go-chi/chi) (91 Go
  files at commit `7a71d40`) and [fzf](https://github.com/junegunn/fzf)
  (92, at `1ae21f2`):

  | | chi | fzf |
  | --- | --- | --- |
  | `Read` of every file, whole | 34.0% fewer | 33.2% fewer |
  | A long file opened with no limit: its outline, for the file | 2,900 for 52,511 | 18,245 for 261,509 |
  | `Grep` for a name the project declares, the lines that match | 35% fewer | 27% fewer |
  | `git show` of 40 commits | 27% fewer | 15% fewer |
  | The longer files read 50 lines at a time: calls | 93 for 171 | 355 for 611 |
  | Tokens a call of those returns | 1.19 times | 1.13 times |

  A copy has about half the lines of its file, so half the calls read it,
  and each returns a little more. `python3 bench/calls.py` counts these;
  [bench/README.md](bench/README.md#what-a-call-returns) has the numbers,
  and the same calls on the copies of version 0.2.0, which packed lines to
  160 bytes. There a search cost 1.9 times a search of the real files, a
  call for 50 lines returned 3.4 times as much, and `git show` was
  refused: to look over a change the agent read the changed copies again,
  which is 3.5 times the diff on chi and 20 times on fzf.
- **Tokens as Claude counts them**, in sessions that read files whole
  through versions 0.1 and 0.2: 31 files of Go's own source tree took
  30.2% fewer through the plugin (143,857 to 100,449), what the plugin
  itself says included. Another sample of 31 files gave 33.8%, and six of
  those 33% to 34% on Haiku 5.5, Sonnet 5.6 and Fable 5.2 alike. Carried
  over to that whole tree, reading every file once would take about 27%
  fewer tokens. [bench/README.md](bench/README.md#tokens) has the counts
  and what they come to in money. The copies of those versions had well
  under half the lines today's have, and `Read` puts a number in front of
  every line: by `o200k_base` a whole read saves four to six points less
  now (37.1% then, 34.0% now on chi). Of today's copies Claude Sonnet 5.6
  counted three as `Read` returns them: 20.7% fewer tokens than their
  files (32,510 to 25,767), where `o200k_base` has 35.6%. Indentation and
  the spaces inside a line cost Claude nothing. What a copy saves it is
  its comments and blank lines, 14 points, and its lines, at about three
  tokens each.
- **Tokens without line numbers**, as Claude Opus 5.6 counts the text of
  nine files of this repository: 22.5% fewer (25,135 to 19,481), and 24.2%
  with short names on. These were counted when copies still joined
  declarations with `;`.
- **Bytes**: 39.4% fewer across the standard library of Go 1.27.5 (8,095
  files, every one restored exactly), and 44.6% with short names on.
- **Three outside projects** (gin, caddy, fzf; 632 files): 28% to 38% fewer
  bytes and, as OpenAI's `o200k_base` counts the text, 27% to 36% fewer
  tokens. Every file restored exactly. With the copies of version 0.2.0
  each project also built and passed `go vet` from its mirror; that needs
  the projects' modules and was not run again. See
  [bench/README.md](bench/README.md).
- **Go builds from its mirror.** With the copy in place of every Go file
  under `src/` of Go 1.27.5, `make.bash` builds the compiler, the runtime,
  the standard library and all 21 commands, and `go vet std cmd` finds
  nothing. With the copies of version 0.2.0 the standard library also
  built for all 47 platforms, and of 380 packages with tests 355 passed;
  the 25 that failed read source files as data or compare line numbers,
  and pass on the untouched tree. Those two runs were not repeated. See
  [bench/README.md](bench/README.md#gos-own-tree).

- **A working session on small files came out even with version 0.2.0.**
  Ten messages that add a feature to chi (93 Go files; the two it works
  in are 17 and 22 KB), on Sonnet 5.6, cost $0.98, $1.06 and $1.18
  without the plugin and $1.01 with it. Without it the agent read 200
  lines at a time, 39,000 to 49,000 characters in all; with it, it read
  the copies whole, 27,000. Reading is a small part of such a session:
  most of the cost is what the agent writes, and the context it carries
  from step to step. One session does not show a saving. The session
  before it cost $1.27, because the agent read each file a second time by
  the copy's path before editing; a `Read` now says that is not needed.
  Where that version lost is in the first item above: a search, a read of
  a part, a look at its own change. Version 0.3.0 is made for those.
- **Eight real bugs, fixed with and without.** Fixes that eight projects
  made between July and December 2026, each given to Sonnet 5.6 as the
  code before the fix and the tests of the fix, through a stand-in for
  Claude Code's tools that runs the plugin's hooks. Every session fixed
  its bug. Version 0.3.1 saved nothing: the eight sessions added 167,781
  tokens to their context with it and 169,454 without. The agent read
  more code through it, in windows of lines that hold twice as much; its
  searches cost what they did before; and the plugin's own notes and the
  agent's checks of its edits came on top. Version 0.4.0 says where a
  declaration begins and ends, lays a search out by file, and says less.
  Run three times with it and three times without, twice of those with
  the release as an install fetches it, the eight sessions added 145,814
  tokens with it and 153,893 without: 5.2% fewer, and by how the runs
  differ anything from 19% fewer to 8% more. The rounds had 11.6% fewer,
  4.2% fewer and 1.1% more: these sessions do not show a saving to be
  there. Searches returned a third less. A read of a part costs more than
  without the plugin, because an agent asks for it as a count of lines
  and a line of a copy holds twice the code. And the outline, which saves
  most, was not asked for once: no agent opened a long file whole. Told
  to open the long file first, in four of the fixes, the agent read the
  outline and then the lines it needed: 74,714 tokens where the sessions
  without the plugin added 114,064, 34.5% fewer. A less dense copy, on
  the lines of the source, was tried in two rounds and did no better:
  the agent read more lines of it.
  [bench/README.md](bench/README.md#real-sessions) has the method and the
  numbers.

Two things to know before relying on it:

- The agent does not see comments, so it loses whatever they explain.
- Line numbers in a mirror copy are its own. Compiler and test output
  names lines of the original, and the plugin adds the copy's line for the
  places such output names.

## Use with Claude Code

Laconic comes as a Claude Code plugin. Once it is installed there is
nothing to run: every session in a git repository with Go files reads the
compact copies and writes through them.

### Install the plugin

You need:

- Claude Code on Linux or macOS;
- `git`;
- `curl`, or Go 1.25 or later, so that the plugin can get its binary.

**1. Install.** In a terminal:

```sh
claude plugin install laconic --marketplace stgleb/laconic
```

or, inside a Claude Code session:

```
/plugin install laconic --marketplace stgleb/laconic
```

This adds this repository as a plugin marketplace and installs the plugin
from it for your user, so it is on in all your projects. It needs
Claude Code 2.1.275 or later. On an older one, do the two steps apart:

```sh
claude plugin marketplace add stgleb/laconic
claude plugin install laconic@laconic
```

**2. Start a new session.** Plugins are loaded when a session starts, so
quit Claude Code and open it again in your repository.

**3. Check that it is on.**

```sh
claude plugin list        # shows laconic@laconic, enabled
ls .laconic               # in the repository, after the first session
```

Then ask Claude to read a Go file: what it gets has no comments and no
indentation.

### What happens in a session

The agent only ever gets the compact form of a Go file, and only ever
changes that. laconic alone reads and writes the real files.

- **At the start of the session** the mirror is built, or brought up to
  date, and the agent is told how files are served. No `laconic.json` is
  written; if the repository has one, its settings are used.
- **`Read` of a Go file** returns its compact copy: whole, by `offset` and
  `limit`, and whatever its size. Line numbers are the copy's.
- **A long file opens as its outline.** A `Read` with no `limit` of a file
  whose copy has more than 300 lines returns what the file declares and
  where: `40..96: func(b*builder)processAxis(...)` for each declaration,
  and the cases of the switches of long functions. The agent reads the
  lines it needs, with `offset` and `limit`, from the copy.
- **`Grep`** searches the compact copies and shows the files under their
  own paths, with the copy's line numbers, so a line it finds can be read
  with `Read` at that number. A `glob` or `type` that picks Go files picks
  their copies. Files of other kinds are not in the mirror: if some of
  them match too, a note names them.
- **A pattern written for the file finds the copy.** A copy has none of
  gofmt's spaces, so the search runs with a pattern in which a space may
  be absent: `func \(d \*T\) f` finds `func(d*T)f`.
- **What a search finds is laid out by file**: the path once, then the
  lines with their numbers. A match on the first line of a declaration is
  numbered `first..last`, so that it can be read as one piece, and lines
  asked for after such a match (`-A`) stop where it ends.
- **To change a file** the agent edits or writes the compact copy,
  `.laconic/mirror/<same path>.lc`. The first `Read` of a file in a
  conversation says where that is, and that the copy counts as read. The
  change is merged into the real file at once, which keeps its comments
  and layout, and the agent is told in a few words that it is there. A
  change that cannot be merged is undone and the agent is told why. An `Edit` or `Write` that names the real file is sent to the
  copy, or refused with the copy's path.
- **The copy stays as the agent left it** for the rest of the
  conversation, so it can go on editing the text it wrote, comments
  included: rewording or removing a comment of its own changes the real
  file the same way. That holds when the conversation is resumed, and
  after it is compacted. A new conversation starts from compact copies
  again.
- **New files** are written at their normal path, and their copy is the
  file as written until a new conversation starts.
- **`git diff`, `git show`, `git log -p` and `git blame`** print Go files
  in compact form, so the agent looks over a change as a diff of the text
  it reads and writes. This holds for the shell commands of the session
  only: laconic is set as git's `textconv` filter in their environment,
  and nothing is written to the repository's git settings or to yours.
- **Other shell commands that would print or overwrite a Go file** are
  refused, with a pointer to `Read`, `Grep` or `Edit`: `cat`, `head`,
  `sed`, `awk`, `grep`, `>` and `tee`. Building, testing, `gofmt -l`,
  `gofmt -w`, `git status` and the rest run as they are.
- **Compiler and test output** names lines of the real file. A note with
  the output gives the copy's line for each place it names, up to ten.
- **`Glob`** and shell output leave `.laconic/` out.

All it writes in a repository is `.laconic/`, which ignores itself in git
and can be deleted at any time. Outside a git repository, and in one
without Go files, the plugin does nothing.

### The binary

The plugin itself is three small files; the work is done by the `laconic`
binary. The first session gets it:

1. It downloads the build for your machine from the release of this
   repository that has the plugin's version, and checks its SHA-256 against
   the release's `checksums.txt`. There are builds for Linux and macOS,
   amd64 and arm64.
2. If there is no such build, no `curl`, or the checksum is wrong, it runs
   `go install github.com/stgleb/laconic/cmd/laconic@v<version>`.
3. If neither works, the plugin says so when a session starts and does
   nothing. Sessions go on as if it were not installed.

A version that has no release yet has nothing to download and no tag to
build from. For that case see [From a checkout](#from-a-checkout).

The binary is kept in `~/.cache/laconic` (`$XDG_CACHE_HOME/laconic` if that
is set), one file per version, so later sessions start without a download.

| Variable | Effect |
| --- | --- |
| `LACONIC_OFF=1` | The plugin does nothing in sessions started with it. |
| `LACONIC_BIN=/path/to/laconic` | Run this binary; download and build nothing. |
| `LACONIC_RELEASES=<url>` | Fetch release builds from here instead of GitHub: a mirror inside your network, for example. Expects `<url>/v<version>/laconic_<os>_<arch>` and `checksums.txt` beside it. |

### For a whole team

Install for the project instead of for yourself, from the repository's
root:

```sh
claude plugin marketplace add stgleb/laconic --scope project
claude plugin install laconic@laconic --scope project
```

This writes `.claude/settings.json`:

```json
{
  "extraKnownMarketplaces": {
    "laconic": {
      "source": { "source": "github", "repo": "stgleb/laconic" }
    }
  },
  "enabledPlugins": {
    "laconic@laconic": true
  }
}
```

Commit that file. People who open the repository and trust it are then
asked by Claude Code to install the plugin, and each confirms once.

### Update, turn off, remove

```sh
claude plugin update laconic@laconic      # then start a new session
claude plugin disable laconic@laconic     # off, still installed
claude plugin enable laconic@laconic
claude plugin uninstall laconic@laconic
claude plugin marketplace remove laconic
```

An update brings a new version number, and the binary of that version is
fetched by the next session. To clean up after an uninstall, delete
`~/.cache/laconic` and the `.laconic/` folder of each repository.

### From a checkout

To try a change, or a version that has no release yet, build the binary and
load the plugin's folder for one session:

```sh
go build -o /tmp/laconic ./cmd/laconic
LACONIC_BIN=/tmp/laconic claude --plugin-dir ./claude
```

### Before relying on it

- **Prompts and diffs name the copy.** A permission prompt for an edit, and
  the diff Claude Code shows for it, are of the compact copy. Review changes
  with `git diff`.
- **Permission rules that name source paths do not cover the copies.** A
  rule such as `Edit(src/**)`, or a `Read` deny rule on a Go file, says
  nothing about `.laconic/mirror/`.
- **The agent does not see comments.** It cannot learn from a doc comment
  what a function is for, and cannot bring one up to date when it changes
  the code below. Comments it writes itself are kept, next to the ones
  already there.
- **Line numbers in compiler and test output are the real file's.** The
  agent has the copy. For the first ten places a command names, a note
  gives the copy's line; past those it finds the place by name with
  `Grep`.
- **The shell fence has gaps.** A plain `cat file.go` is refused. A script
  that opens the file, a name in a variable, `xargs`, or a copy read under
  another name is not: no hook can change what a program reads.
- **The agent's `git diff` is of compact text,** and yours is not: the
  filter is set through the file Claude Code gives a session for its
  environment (`CLAUDE_ENV_FILE`). Without that file, or in a repository
  whose `.gitattributes` take Go files out of diffs (`-diff`, `binary`),
  the filter is left off and `git diff` on Go files is refused as it was:
  the agent then has `git diff --stat` and a `Read` of the copy. `git
  stash show -p`, `git show <commit>:<file>` and `git log -L` print the
  real text whatever the filter, and stay refused. So does a diff that is
  sent to a file, `git diff > fix.patch`: compact text does not apply as
  a patch. `git format-patch` writes real ones, as always. The compact
  form has no comments, so a change to a comment alone shows as no change.
  In another repository, and in another work tree of this one, the same
  shell gets the real text: the filter is for the files the agent reads
  in compact form.
- **How far it has been tried:** Claude Code 2.1.358 with Haiku 4.5,
  Haiku 5.5 and Fable 5.2, on a three-function project and on
  [fzf](https://github.com/junegunn/fzf) (92 Go files, 1 MB), with the
  plugin installed from this repository by the command above: adding an
  option across two large files, fixing a bug from a failing test, adding
  a file, three changes to one file with tests, reading through a
  subagent, an edit that does not parse, a refused `Write`, `Glob`. Every
  session ended with the project building, formatted, its tests and a
  held-back set of tests passing, no comment lost, and the mirror
  verifying. The binary came from release files built as the workflow
  builds them and served from disk, checksum checked. On Go's own tree
  (11,516 Go files, 100 MB) the hook at the start of a session built the
  mirror in 21 seconds, and sessions read files through it; nothing was
  edited there. With release `v0.1.0` published, one more session ran on
  the plugin as installed, with nothing cached: the binary came from the
  GitHub release, checksum checked, and a fix made through the copy landed
  in the real file with its comments. `go install` of that version works
  too. All of that was with releases 0.1.x, which served only whole reads
  from the copy. Version 0.2.0, which serves every read and search from it
  and refuses the shell commands above, was tried with Haiku 5.5 on a
  ten-step script in a small project, and with Sonnet 5.6 in three
  sessions of ten messages that add a feature to
  [chi](https://github.com/go-chi/chi) (93 Go files). The first of those
  found a crash in the plugin, which is fixed and has a test; the two
  after it ran without a failed hook, and all three ended with chi
  building, its tests and a held-back set passing, and the mirror
  verifying. Version 0.3.0 has not been run in a session. What it changes
  (a statement to a line, copies named `.lc`, git's filter, the copy's
  lines for command output, copies kept over a resume and a compaction)
  was tried by sending its hooks the events Claude Code documents, and
  git, gofmt and ripgrep were run for real on what the hooks set up.
  Versions 0.3.1 and 0.4.0 then ran in sessions that fix real bugs, eight
  with 0.3.1, eight with a trial of 0.4.0 and twenty-four with 0.4.0,
  sixteen of them with the release as the plugin's launcher fetches it,
  with Sonnet 5.6 working through a stand-in for Claude Code's tools that
  sends every call to the hooks and applies what they answer; every
  session fixed its bug, with no call refused and no edit lost. What 0.4.0 adds (a long file as its
  outline, a search laid out by file with the lines a declaration spans,
  a pattern made for the copies) has been run that way only, and not in
  Claude Code itself. None of those sessions asked for a long file with
  no limit, so four more were run that were told to open one: each read
  the outline, then parts of the copy, and made its fix. Not tried:
  sessions that
  compact or resume, short names, macOS.
- **On a very large repository each call waits.** Every hook call looks
  at all files for changes, and a `Read`, `Edit`, `Write`, `Grep` or shell
  command makes one or two: 0.5 s each in Go's own tree, 0.02 s in fzf.
- Cloud sessions do not load plugins installed for a user, and Windows is
  not supported.

## Install the command-line tool

The plugin does not need this. Install the tool to use laconic by hand, or
with another agent.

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
laconic hook <event>   # answer a Claude Code hook; the plugin runs this
laconic textconv <file>   # print a file in compact form; git's filter in a session
```

`init` creates two things:

- `laconic.json` at the repository root, listing the enabled plugins and
  settings. Commit it.
- `.laconic/`, holding the mirror, the restore tables and the state. It
  ignores itself in git.

`laconic.json` is optional. The Claude Code plugin sets a repository up
without one, with the default settings: the Go plugin, short names off.
`status`, `sync` and `verify` work in such a repository too. Write the file
only to change a setting; the plugin then follows it.

### What sync does

| What changed since the last sync | Result |
| --- | --- |
| The original | The mirror copy and its table are rebuilt. |
| The mirror copy | The edit is merged into the original. Code the edit did not touch keeps its comments and formatting exactly. |
| The mirror copy, and the result does not parse | The original is left alone, the copy is saved under `.laconic/rejected/`, and a warning is printed. |
| The mirror copy, and its restore table is missing or changed | The same: without the table an edit cannot be read back. |
| Both | The original wins. The mirror edit is saved under `.laconic/rejected/` with a warning. |
| The original was deleted | Its mirror copy and table are removed. |

New code is laid out as gofmt lays it out. If the original was
gofmt-formatted, gofmt formats the result. If gofmt would change the file
somewhere, as it would an older file with a comment it now spaces
otherwise, gofmt lays out the lines of the edit only: every line the edit
does not touch stays as it is, byte for byte.

A comment at the end of a line stays there when the edit changes or extends
that line. A new function or type at the top level gets a blank line above
it.

A mirror made by an older laconic, or under other settings, is rebuilt
whole by the next `sync`. Only one `init`, `sync` or hook works on a
repository at a time; the others wait for it.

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
//laconic:names A=Repo E=MirrorPath H=Status I=Entry J=Mirrored K=MapPath Q=MirrorHash U=MapHash a=err c=rel h=table o=edited q=hash x=current ...
func(r*A)copyState(c string,e*I)(o,h[]byte,x bool){
if e.H!=J{
return nil,nil,true}
min,a:=os.ReadFile(r.E(c))
x=a==nil&&q(min)==e.Q
if a==nil&&!x{
o=min}
if t,a:=os.ReadFile(r.K(c));a==nil&&q(t)==e.U{
h=t}
return o,h,x&&h!=nil}
```

What gets a short form:

- Only names the file itself declares: functions, methods, types, fields,
  constants, variables, parameters, labels. Names from other files and from
  libraries stay as written (`os.ReadFile` above), and so do built-ins, the
  package name and import names.
- Only names used often enough. The bytes a short form saves must be twice
  what its entry on the first line costs, which is why `copyState` above
  is still spelled out.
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
go test ./...          # everything; the standard-library run takes a minute or two
go test -short ./...   # quicker: only part of the standard library
go test ./e2e          # builds the binary and runs it on this repo's own code,
                       # and checks the Claude Code plugin's files and script
claude plugin validate claude   # the plugin manifest and hooks
python3 bench/bench.py # runs it on gin, caddy and fzf; see bench/README.md
python3 bench/calls.py # counts what an agent's calls return, on chi and fzf
bench/gotree.sh        # builds Go itself from its mirror copies; see bench/README.md
```

Every push that changes more than documentation is checked by the `ci`
workflow, in three jobs:

- **Tests**: formatting, `go vet` and the unit tests.
- **Self-mirroring**: the end-to-end tests, which mirror this repository
  with its own binary and build, vet and test the copies in place of the
  source; then the checkout itself is mirrored and verified.
- **Benchmark on the Go repository**: `bench/gotree.sh` on the official Go
  repository, which the job clones on the runner at the release named in
  `.github/workflows/ci.yml`. The tree is mirrored, Go's compiler, runtime,
  standard library and commands are built from the copies, and the sizes,
  times and token counts go on the run's summary page. Go's source is
  fetched for the run only; none of it is kept here.

This repository uses laconic on itself: `laconic.json` is checked in, and the
end-to-end tests build, vet and test the minified copy of our own source in
place of the originals.

### Releasing

The plugin downloads the binary of its own version, so a version is three
things that must agree: `version` in `claude/.claude-plugin/plugin.json`,
`version=` in `claude/scripts/laconic`, and a git tag.

1. Set the new version in both files. `go test ./e2e` fails if they differ.
2. Merge to `main`. The `release` workflow runs there too: it checks the
   two files against each other, runs the short tests and builds
   `laconic_<os>_<arch>` for Linux and macOS on amd64 and arm64, and
   publishes nothing.
3. Publish. On GitHub: Actions, `release`, Run workflow, on `main`. Or
   push the tag: `git tag v0.4.0 && git push origin v0.4.0`. Either way
   the same build is published with `checksums.txt` as the GitHub release
   `v<version>`, and the tag is made if it is not there. A version that is
   released already is refused.

People who have the plugin get the new version with
`claude plugin update laconic@laconic`.

See [ARCHITECTURE.md](ARCHITECTURE.md) for how it is put together.

## License

[MIT](LICENSE).
