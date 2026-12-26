# Benchmark on outside projects

`bench.py` runs laconic on three popular Go projects, each pinned to a
commit, and measures size, speed, edits and whether the mirror is still the
same program. `calls.py` counts what an agent's calls give back with the
plugin and without: [What a call returns](#what-a-call-returns).
`gotree.sh` asks whether the mirror is the same program of a much larger
body of code, [Go's own tree](#gos-own-tree), and that section also has
token counts as Claude makes them.

| Project | Commit | Go files | Lines |
| --- | --- | --- | --- |
| [gin](https://github.com/gin-gonic/gin) | `78e2377` | 103 | 26,119 |
| [caddy](https://github.com/caddyserver/caddy) | `5d7ae8c` | 437 | 142,776 |
| [fzf](https://github.com/junegunn/fzf) | `1ae21f2` | 92 | 36,534 |

## Run it

```sh
python3 bench/bench.py                    # everything, about 5 minutes
python3 bench/bench.py --skip-tests gin   # one project, without its test suite
```

Needs go, git, node and npm, and network access to GitHub, the Go module
proxy and npm. Nothing is written into this repository: clones, binaries and
`results.json` go under `laconic-bench` in the system temp folder, or the
folder given with `-w`. A summary table is printed at the end.

`calls.py` is run the same way, and is described with its results below.

## Results

Size and edits were run on 2026-12-26 with the copies of version 0.3.0,
which have a line to a statement, with Go 1.27.5 on Linux. Speed, the
build of the edited originals and the tests on the mirror are of the run
of 2026-12-25, with the copies of version 0.2.0, on 4 cores of a 2.1 GHz
Xeon: they need the projects' modules, which the machine of the later run
could not fetch. [results.json](results.json) holds the raw numbers of
that earlier run. In every table the figure in brackets is with short
names on.

### Size

| | gin | caddy | fzf |
| --- | --- | --- | --- |
| Files mirrored | 103 of 103 | 437 of 437 | 92 of 92 |
| Bytes saved | 27.5% (35.3%) | 38.3% (45.8%) | 30.9% (44.1%) |
| Tokens, originals | 201,900 | 1,202,336 | 323,318 |
| Tokens, mirror | 148,229 (144,050) | 765,158 (741,969) | 225,840 (219,998) |
| Tokens saved | 26.6% (28.7%) | 36.4% (38.3%) | 30.1% (32.0%) |
| Tokens saved, files other than `_test.go` | 43.2% (45.2%) | 46.0% (48.3%) | 31.8% (33.7%) |
| Tokens saved by removing comments only | 14.3% | 23.6% | 14.4% |
| Restore tables, compared with the originals | 50% (68%) | 57% (76%) | 58% (89%) |
| Lines in the mirror | 13,714 (13,779) | 70,253 (70,484) | 20,829 (20,823) |
| Longest mirror line, bytes | 289 (1,005) | 1,155 (1,687) | 2,761 (12,460) |
| Mirror bytes on lines over 2,000 bytes | 0.0% (0.0%) | 0.0% (0.0%) | 0.4% (3.1%) |

Tokens are counted with OpenAI's `o200k_base` encoding (`count.mjs`), which
runs offline. They are not Claude's counts, so they do not compare directly
with the figures in the main README. `cl100k_base` gives savings within one
point of these. Where both were measured, on [Go's own tree](#tokens),
Claude counted half as many tokens again for a file and three quarters more
for a copy, so the saving came out smaller than `o200k_base` has it.

These are counts of the text alone, and by them a line to a statement
costs nothing: with the 160-byte lines of version 0.2.0 the three projects
saved 26.3%, 36.1% and 30.0%. `Read` puts a number in front of every line,
and a copy now has three times the lines. Counted as `Read` returns it, a
copy saves four to six points less than it did;
[What a call returns](#what-a-call-returns) counts it that way.

"Removing comments only" is the original printed by `go/printer` without its
comments (`stripc`). What the mirror saves beyond that comes from layout.

Every mirror copy restored to its original, and none came out larger.

### Speed

| | gin | caddy | fzf |
| --- | --- | --- | --- |
| `init`, seconds | 0.24 (0.25) | 1.03 (1.20) | 0.34 (0.37) |
| `init`, peak memory | 20 MB | 20 MB | 48 MB |
| `sync` with nothing to do, seconds | 0.02 | 0.04 | 0.02 |
| `verify`, seconds | 0.01 | 0.04 | 0.02 |
| `sync` after an edit to every copy, seconds | 0.60 (0.75) | 2.95 (3.73) | 0.86 (1.05) |

Each time is the median of five runs, except the last row, which is one run.
These are of version 0.2.0. Version 0.3.0 does the same work for a file; on
the two cores of the later run its `init` took 0.26, 1.14 and 0.53 s.

### Edits

Two edits are made to mirror copies and synced back, once per mode:

- **append**: a new one-line function at the end of every copy;
- **body**: a statement put before the first `return nil}` of every copy
  that has one.

| | gin | caddy | fzf |
| --- | --- | --- | --- |
| append: copies edited, merged | 103, 103 | 437, 437 | 92, 92 |
| body: copies edited, merged | 21, 21 | 189, 189 | 20, 20 |
| Warnings | 0 | 0 | 0 |
| Originals still build and pass `go vet` | yes | yes | yes |
| Originals that stopped being gofmt-formatted | 0 | 0 | 0 |

Every original changed by one or two lines and nothing else. The counts
are of the later run, and are what the earlier one gave; that the edited
originals build was checked in the earlier run only.

For **append**, all 632 files gained two lines: a blank line and the
function.

For **body**, 158 of the 230 files gained one line. In 51 the `return` had a
blank line above it, and the new statement got a blank line on both sides.
In 21 one line was replaced instead: the edited function was written on one
line and stays on one.

### The mirror as the program

Every Go file is replaced by its mirror copy (short names off), and the
project is built, vetted and tested next to an untouched copy. This is of
the run with the copies of version 0.2.0; with a line to a statement it
was done for this repository, by its own tests, and for
[Go's own tree](#gos-own-tree).

| | gin | caddy | fzf |
| --- | --- | --- | --- |
| Mirror builds, passes `go vet` | yes | yes | yes |
| Tests as cloned: pass, fail, skip | 742, 2, 2 | 3041, 6, 24 | 350, 0, 5 |
| Tests on the mirror: pass, fail, skip | 737, 7, 2 | 3041, 6, 24 | 350, 0, 5 |
| Tests with a different outcome | 5 | 0 | 0 |

The five gin tests read `gin.go` while they run: they serve the file and
look for a line of it in the response. They fail because the file on disk
is the mirror copy, which is not how laconic is used: the originals stay in
place and are what gets compiled. With one line to a declaration, as copies
were before, five more failed: they check the stack trace of a panic, which
quotes source lines.

The tests that fail in both trees fail for reasons of the machine: one gin
test expects not to run as root, and caddy's proxy-protocol integration
tests do not get the network they need.

Caddy's integration tests are not steady on this machine.
`TestACMEServerWithDefaults` passed in both trees in this run and failed in
both in the one before. In other runs `TestReverseProxySNIPlaceHolder`
failed once, and `TestH2ListenerWithTLS` once, in the untouched tree only.

## What a call returns

A session is not made of whole files. An agent searches, reads the part a
search pointed at, and looks over what it changed. `calls.py` counts what
those calls give back, on [chi](https://github.com/go-chi/chi) at `7a71d40`
and fzf at `1ae21f2`, on the files as they are and through the plugin. The
plugin's side is not a model of it: the script starts a session and sends
every call to the hooks of the binary, as Claude Code does, and counts what
they answer and what the tool then returns.

```sh
python3 bench/calls.py                  # this checkout, both projects
python3 bench/calls.py --bin <laconic>  # another build, such as a release
```

It needs go, git, ripgrep, node and npm, and network access to GitHub and
npm. Clones and `calls.json` go under `laconic-calls` in the system temp
folder, or the folder given with `-w`.

Run on 2026-12-26, with a build of the commit tagged `v0.2.0`, with
version 0.3.0 and with version 0.4.0. Tokens are `o200k_base`, of the text
as the tools give it: a number and a tab in front of every line of a
`Read`, ripgrep's `path:line:` in front of a match, or what the plugin
makes of that. A line of a `Read` is counted whole,
however long. `Read` used to cut a line at 2,000 characters; today it gives
one of 4,900 whole, and no longer says that it cuts any. The script went on
cutting them until [goldmark](https://github.com/yuin/goldmark) showed it:
two generated files there hold lines of up to 37,000 bytes, so most of each
file went uncounted, and little of its copy, which is wrapped at 160 bytes.
Those copies seemed to cost 3.6 and 6.4 times their files to read. chi has
no such line and fzf has one.

chi, 91 Go files:

| | As it is | Version 0.2.0 | Version 0.3.0 | Version 0.4.0 |
| --- | --- | --- | --- | --- |
| Lines of the files, and of their copies | 13,980 | 2,264 | 7,136 | 7,136 |
| `Read` of every file, whole | 140,196 | 88,160 | 93,468 | 92,505 |
| The 4 files that open as an outline: all of each, and the outline | 52,511 | | | 2,900 |
| The 12 files of 300 lines and more, 20 lines a call | 417 calls of 210 | 65 of 873 | 220 of 258 | 220 of 257 |
| The same, 50 lines a call | 171 of 513 | 31 of 1,763 | 93 of 610 | 93 of 609 |
| The same, 200 lines a call | 46 of 1,908 | 13 of 4,116 | 29 of 1,959 | 29 of 1,956 |
| `Grep` for 244 names, the lines that match | 77,845 | 145,856 | 60,403 | 50,614 |
| The same, with two lines around each | 193,536 | 360,619 | 164,415 | 120,585 |
| `git show` of 40 commits | 64,565 | refused | 46,879 | 46,879 |
| A `Read` of each changed file's copy in its place | | | 228,783 | 228,783 |

fzf, 92 Go files:

| | As it is | Version 0.2.0 | Version 0.3.0 | Version 0.4.0 |
| --- | --- | --- | --- | --- |
| Lines of the files, and of their copies | 36,534 | 5,936 | 20,829 | 20,829 |
| `Read` of every file, whole | 391,405 | 240,462 | 263,047 | 261,439 |
| The 14 files that open as an outline: all of each, and the outline | 261,509 | | | 18,245 |
| The 26 files of 300 lines and more, 20 lines a call | 1,516 calls of 213 | 245 of 844 | 867 of 244 | 867 of 244 |
| The same, 50 lines a call | 611 of 529 | 109 of 1,818 | 355 of 598 | 355 of 597 |
| The same, 200 lines a call | 161 of 2,010 | 39 of 4,967 | 99 of 2,145 | 99 of 2,143 |
| `Grep` for 300 names, the lines that match | 86,475 | 167,547 | 76,431 | 62,772 |
| The same, with two lines around each | 230,043 | 514,551 | 222,814 | 161,086 |
| `git show` of 40 commits | 118,456 | refused | 101,231 | 101,231 |
| A `Read` of each changed file's copy in its place | | | 2,357,884 | 2,357,884 |

- **Whole reads.** Every Go file is read once, in one conversation. The
  count through the plugin has the line that names the copy in it, which
  comes with the first read of a file. Version 0.3.0 saves 33.3% and 32.8%,
  where 0.2.0 saved 37.1% and 38.6%: the copies have three times the lines,
  and each has its number. For 15 of chi's files and 13 of fzf's the copy
  and its line cost as much as the file or more; they are files of a few
  lines. Version 0.4.0 saves 34.0% and 33.2%: the line that names the
  copy is shorter, and 11 and 12 files are left that cost as much or
  more.
- **Outlines.** In version 0.4.0 a file whose copy has more than 300 lines
  opens, when it is read with no limit, as the list of what it declares:
  2,900 tokens for the four such files of chi, which hold 52,511, and
  18,245 for the fourteen of fzf, which hold 261,509. The whole of such a
  file is counted in the row above as an agent then gets it, with a limit.
  The outline is a seventeenth of the file; what an agent saves by it is
  what it does not go on to read.
- **Reads of a part.** The longer files are read from the first line to
  the last, so many lines a call; "417 calls of 210" is the number of
  calls and the tokens one returns. A copy has half the lines of its file,
  so half as many calls read it, and a call returns 3% to 23% more. With
  the lines of 0.2.0 a call returned two to four times as much, and the
  line that names the copy came with every one. Read to the end in parts,
  a file costs a third less than as it is in either version; an agent that
  wants one function pays by the call. A table of values is the exception
  that is left: it is packed into lines of 160 bytes, and `normalize.go`
  in fzf, 589 lines as written, is 49 lines as a copy, which return more
  than four times what 50 lines of the file do.
- **Searches.** Every function, method and type that is declared outside
  test files, 300 of them at most, is searched for as a whole word in
  `*.go`, as Claude Code's `Grep` searches in content mode, with the first
  250 lines of a result counted. Version 0.3.0 returns 22% and 12% fewer
  tokens than a search of the real files, and 15% and 3% fewer with two
  lines around each match; a search costs more than on the real files for
  11 of the 244 names and 25 of the 300. Version 0.4.0 names a file once
  for all its lines and numbers a declaration's first line with its last:
  35% and 27% fewer tokens than a search of the real files, 38% and 30%
  fewer with two lines around each match, and more than on the real files
  for 7 and 13 of the names. Version 0.2.0 returned 1.9 times
  the tokens of the real files, and more for 219 and 289 of the names:
  every match brought a line of 160 bytes.
- **Diffs.** The 40 latest commits that change Go files, each as `git show`
  prints its change to them: in a plain shell, and in one that first ran
  the file the session's hook wrote for its environment. Version 0.3.0
  prints 27% and 15% fewer tokens than the plain diff. Version 0.2.0
  refused the command, and the agent read the changed files again. The
  last row is that, with today's copies: 3.5 and 20 times the plain diff.

What the script does not count: what the agent writes, the context a
session carries from step to step, and the calls an agent saves or adds
because of what it is shown. Only a session shows those:
[Real sessions](#real-sessions) is next.

## Real sessions

By the counts above version 0.3 saved a third of what reading takes and
some of what a search takes. In sessions it saved nothing. On 2026-12-26
eight bugs were fixed by an agent four times over: without the plugin,
with version 0.3.1, with a trial of what became version 0.4.0, and with
0.4.0 as built.

- **The bugs** are fixes that eight projects made between July and
  December 2026, after the model was trained: the code as it was before
  the fix, with the tests of the fix added. They fail until the bug is
  fixed. The projects were not used for anything else here: jwt, xpath,
  etree, env, jsonparser, anko, expr and mapstructure, of 6 to 206 Go
  files.
- **The agent** is Claude Sonnet 5.6, one session for a bug and a way of
  working, with one prompt: the report of the bug, the test that fails,
  and that it is done when the whole suite passes. It works through one
  command that stands in for Claude Code's `Read`, `Grep`, `Glob`, `Edit`,
  `Write` and `Bash` and prints what each would return. With the plugin
  that command sends every call to `laconic hook` before and after it, as
  Claude Code does, and applies what the hooks answer. It is not Claude
  Code: its `Read` returns 28,000 characters at most, which cut three
  reads of large files short.
- **What is counted** is the context of the session at its end as the
  model counts it, less the 48,739 tokens such a session holds before its
  first call.

| Fix | Without | 0.3.1 | Trial of 0.4.0 | 0.4.0 |
| --- | --- | --- | --- | --- |
| jwt: an audience claim of the wrong type | 8,186 | 10,176 | 9,643 | 8,798 |
| xpath: a position after a predicate, on the descendant axis | 41,555 | 34,019 | 30,816 | 31,161 |
| etree: removing a token that has no parent | 10,916 | 12,516 | 10,805 | 9,521 |
| env: defaults for zero values only | 11,499 | 12,141 | 12,094 | 12,963 |
| jsonparser: a delete inside an array that is not closed | 25,622 | 31,017 | 18,805 | 20,925 |
| anko: three panics of the interpreter | 26,726 | 24,173 | 15,048 | 19,062 |
| expr: `in` and the tags of a struct | 24,035 | 18,678 | 20,843 | 21,096 |
| mapstructure: a slice of maps into a map that is cleared | 20,915 | 25,061 | 18,412 | 26,208 |
| All eight | 169,454 | 167,781 | 136,466 | 149,734 |
| Tool calls | 76 | 74 | 73 | 75 |
| Lines the reads returned, as lines of the real files | 5,100 | 5,891 | 5,100 | 4,033 |
| Lines the searches returned | 1,134 | 928 | 366 | 876 |
| Sessions that ran `git diff` to look at their change | 2 | 7 | 4 | 4 |

All 32 sessions fixed their bug: the project's whole suite passes, and no
test file was changed.

- **Version 0.3.1 made no difference**: 1.0% fewer tokens, fewer in three
  of the eight and more in five.
- **In this round version 0.4.0 took 11.6% fewer than no plugin**, and its
  trial 19.5% fewer. The trial was the hooks of 0.3.1 with the changes of
  0.4.0 made by the command around them, and a shorter session note of
  its own.
- **It is one run each**, and that is not much. The same session run twice
  differed by 7% to 57% in what it added. The two runs of 0.4.0 taken
  together are 15% below the other two; by how the eight bugs differ,
  anything from 31% fewer to 1% more fits them. The eight fixes were run
  again for that reason: [three rounds](#three-rounds) has 5.2% fewer.

In none of these sessions did the agent ask for a long file with no limit,
so none was given an outline. The four fixes in the longest files, whose
copies have about 800 to 1,100 lines, were therefore run twice more, without the
plugin and with version 0.4.0, with one sentence more in the prompt: to
begin by opening the file of the fix.

| Fix, and the file opened first | Without | 0.4.0 |
| --- | --- | --- |
| jsonparser, `parser.go` | 31,947 | 15,185 |
| mapstructure, `mapstructure.go` | 27,813 | 18,606 |
| xpath, `query.go` | 29,992 | 28,849 |
| etree, `etree.go` | 24,312 | 12,074 |
| All four | 114,064 | 74,714 |
| Tool calls | 36 | 43 |

All eight sessions fixed their bug. Without the plugin the agent was given
the first 28,000 characters of the file, where the stand-in's `Read` ends
a page, and went on from there. With it the agent was given the outline,
3,700 to 11,300 characters with its note, read one to six parts of the
copy by the lines the outline names, and made its change in the copy.
That is 34.5% fewer tokens over the four and fewer in each, by 4% to 52%;
it is four pairs of single runs, of sessions that were told what to open.

### Three rounds

One round is not a measurement: the same session run twice differs by more
than the plugin saves. The eight fixes were run twice more on each side,
with release v0.4.0 as the plugin's launcher fetches it. With the round
above, that is three runs of every fix with version 0.4.0 and three
without.

| Fix | Without, three runs | Mean | With 0.4.0, three runs | Mean | With it |
| --- | --- | --- | --- | --- | --- |
| jwt | 8,186, 11,117, 9,902 | 9,735 | 8,798, 8,510, 10,700 | 9,336 | 4% fewer |
| xpath | 41,555, 24,984, 28,114 | 31,551 | 31,161, 26,015, 26,282 | 27,819 | 12% fewer |
| etree | 10,916, 13,095, 14,451 | 12,821 | 9,521, 10,378, 14,151 | 11,350 | 11% fewer |
| env | 11,499, 12,215, 12,152 | 11,955 | 12,963, 13,553, 14,368 | 13,628 | 14% more |
| jsonparser | 25,622, 26,806, 26,820 | 26,416 | 20,925, 21,058, 17,931 | 19,971 | 24% fewer |
| anko | 26,726, 19,714, 12,883 | 19,774 | 19,062, 14,352, 22,790 | 18,735 | 5% fewer |
| expr | 24,035, 18,442, 25,719 | 22,732 | 21,096, 25,942, 19,644 | 22,227 | 2% fewer |
| mapstructure | 20,915, 19,308, 16,503 | 18,909 | 26,208, 19,759, 22,276 | 22,748 | 20% more |
| All eight | 169,454, 145,681, 146,544 | 153,893 | 149,734, 139,567, 148,142 | 145,814 | 5.2% fewer |

All 48 sessions fixed their bug, in 230 tool calls without the plugin and
224 with it. With the plugin the eight sessions added 5.2% fewer tokens:
11.6% fewer in the first round, 4.2% fewer in the second, 1.1% more in the
third. By how the fixes differ, anything from 19% fewer to 8% more fits
the three rounds. These sessions do not show a saving to be there.

How the sessions read and searched, in the three rounds of each side:

| | Without | With 0.4.0 |
| --- | --- | --- |
| Reads | 59 | 60 |
| Of a whole file | 18 | 14 |
| Of a whole file of more than 600 lines | 3 | 0 |
| Answered with an outline | | 0 |
| Of a part | 41, of 144 lines | 46, of 116 lines of a copy |
| Searches | 49, returning 3,009 lines | 42, returning 2,111 lines |
| What reads returned, `o200k_base` | 104,354 | 75,258 |
| What searches returned | 53,158 | 34,389 |
| Tests, git, edits and notes | 26,781 | 35,064 |

- **The first round's lead was three reads.** In it three sessions without
  the plugin read a long file whole, 28,000 characters each. In the two
  rounds after it no session did, on either side, and no session with the
  plugin ever asked for a long file whole: not one outline was served.
- **A read of a part costs more with the plugin.** An agent asks for a part
  as a count of lines. It asked for fewer of a copy, 116 for 144, and 116
  lines of a copy hold what about 216 lines of the file hold. By Claude's
  count of the three files below, a line of a copy is 19.9 tokens and a
  line of a file 13.5: a read of a part is about 2,300 tokens with the
  plugin and 1,940 without. In one session the agent read 400 lines of a
  copy, half the file, where the session without the plugin read the 130
  lines around the function.
- **Searches cost a third less**, in fewer lines and with a file named
  once.
- **What the plugin says costs a third more** in the rest: its note at the
  start of a session, and a line after every edit, 70 of them here.

`o200k_base` has the tool output of these sessions a fifth smaller with
the plugin, 144,711 tokens for 184,293. Claude's own count of what the
sessions added has it a twentieth smaller, because Claude counts a copy
at more tokens for the same text than `o200k_base` does, and because a
third of what a session adds is the model's own writing.

A less dense copy was tried after that: the file without its comments and
blank lines, on the lines of the source, so that a window of lines holds
what it holds in the file. In two rounds, all sixteen sessions fixing
their bug, the eight added 147,865 and 147,015 tokens: as many as with
the compact copies. The agent read more lines when a line held less,
2,266 in parts per round, where it read 1,774 of a compact copy and 1,962
without the plugin; in characters that is 68,000, 66,000 and 61,000. What
an agent reads at a time is so much text, whatever the text holds. A
denser copy gives it more code for that, not fewer tokens, and a lighter
one gives it less code. The compact layout was kept. The code of the
trial is on the branch `claude/keep-lines-trial`.

Why the copies alone saved nothing, from what the sessions without the
plugin and with 0.3.1 called for and got:

- **Reading is two fifths of a session.** Of what a session without the
  plugin added, 39% was files read, 19% what searches returned, 8% the
  output of tests and git, and 35% the model's own thinking and writing,
  which no copy shortens. (These are the model's counts, made for samples
  of each kind and scaled up.) And all of that is a third of the context:
  every call carries the 48,739 tokens from before the first one too.
- **A copy saves Claude a fifth, not a third.** See the next table.
- **The agent read more code.** It asks for a file in lines, a window of
  200 or 400, and a line of a copy holds about twice the code. With 0.3.1
  the reads returned 15% more code than without, and two to three times
  as much in five of the eight sessions. So the reads cost 10% less, not
  the 22% that a line of code costs less.
- **Searches cost the same.** Fewer lines came back, each a whole
  statement; 2% more tokens.
- **The plugin spoke.** Its notes were 4,300 tokens over the eight
  sessions, and seven sessions ran `git diff` to see whether the change
  they had made in a copy was in the file.
- **A pattern missed.** `func \(d \*Decoder\) decode(Map|MapFromSlice)\b`
  found no function in the copies, where gofmt's spaces are gone. The
  session read 440 lines to find it.

Three files as a `Read` returns them, with a number in front of every
line, counted by Claude Sonnet 5.6 and by `o200k_base`. The files are
`build.go` of xpath, `vm/vmStmt.go` of anko and `decode_hooks.go` of
mapstructure, 2,413 lines. Claude's count is of a session that reads the
file, less one that reads a file of one line.

| | Lines | Claude | `o200k_base` |
| --- | --- | --- | --- |
| The files | 2,413 | 32,510 | 21,149 |
| Without comments and blank lines | 1,999 | 27,853, 14.3% fewer | 18,090, 14.5% fewer |
| And without indentation | 1,999 | 27,931, 14.1% fewer | 16,218, 23.3% fewer |
| And closing brackets on the line before | 1,540 | 26,490, 18.5% fewer | 14,903, 29.5% fewer |
| The copies | 1,292 | 25,767, 20.7% fewer | 13,627, 35.6% fewer |

Indentation costs Claude nothing, and neither do the spaces inside a line:
the copies have 248 lines fewer than the layout above them and are 723
tokens shorter, about what 248 lines cost at the 3.1 tokens a line that
the step before shows. What a copy saves Claude is its comments and blank
lines, and its lines. `o200k_base` credits the spaces as well, and has the
copies a third smaller where Claude has them a fifth smaller.

Other tokenizers count as `o200k_base` does. The same three files as a
`Read` returns them, by the open tokenizer files of each model family,
which is not a count by the models themselves:

| Tokenizer | The copies | Indentation, a line |
| --- | --- | --- |
| `o200k_base`, of OpenAI's models since GPT-4o | 35.6% fewer | 0.94 tokens |
| `cl100k_base`, of GPT-4; Llama 3.1 counts the same | 35.9% fewer | 0.94 |
| Qwen 3 | 38.3% fewer | 0.94 |
| Mistral Nemo | 35.7% fewer | 0.94 |
| DeepSeek V3 | 32.0% fewer | 0.94 |
| Gemma 3 | 29.5% fewer | none |
| Claude Sonnet 5.6, counted by the model | 20.7% fewer | none |

A thousand characters of a copy are 530 tokens for Claude, and a thousand
of the file 454: the same amount of text costs a sixth more as a copy. For
`o200k_base` they are 280 and 296. No agent on one of those models was
tried.

What version 0.4.0 changes is therefore not the copies. It tells the agent
where a declaration ends, so that it reads that and not a window; it
returns a search by file; it lets a pattern find the copy; and it says
less. In the first round the reads with it returned no more code than
without the plugin, as much in the trial and a fifth less as built, where
0.3.1 returned 15% more. Over three rounds that is not what was seen: a
read of a part is still a window of lines, and a line of a copy holds
twice the code.

## Go's own tree

`gotree.sh` copies the source tree of the Go on PATH, mirrors it, puts the
mirror copy in place of every Go file under `src/`, and builds Go from the
result with `make.bash`: compiler, linker, runtime, standard library and
commands. With `-s` it takes another tree, such as a clone of the Go
repository at a release tag. The `ci` workflow runs it that way on every
push, on a clone it makes for the run, and puts what it prints on the
run's summary page.

```sh
bench/gotree.sh                           # mirror, build and vet: about 6 minutes
bench/gotree.sh --test --cross --tokens   # everything below: about 35 minutes
```

It writes about 2.5 GB under `laconic-gotree` in the system temp folder, or
the folder given with `-w`, and up to 15 GB with every option, most of it
build caches. `--tokens` needs node and npm.

Run on 2026-12-25 on Go 1.27.5, on the machine above, with the copies of
version 0.2.0. On 2026-12-26 the script's plain run and `--tokens` were
repeated with the copies of version 0.3.0, on two cores of another machine.
Sizes and the token table are of that run, times of the first; the table
of what builds has a column for each.

### The mirror

| | |
| --- | --- |
| Go files in the tree | 11,516, 100.5 MB |
| Mirrored | 11,500, with 38.4% fewer bytes |
| Served unchanged | 16 |
| `init` | 21 s |
| `verify` | 1 s; every copy restores to its original |
| The plugin's hook at the start of a session, mirror up to date | 0.5 s |
| The plugin's hook on `Read`, `Edit`, `Write` or `Grep` of Go files | 0.5 s |

The 16 are inputs to compiler tests that are wrong on purpose, such as a
string left open, and do not scan.

Each call of a hook looks at every file of the repository to see whether it
changed. That is where the time of the last two rows goes; in fzf, with 92
Go files, the same two calls take 0.02 s.

### Go built from its mirror

The copies of the 6,837 Go files under `src/`, outside `testdata`, take the
place of the files: 90.1 MB become 54.4 MB, and 2,896,923 lines become
1,548,385. Files under `testdata` are input to tests and stay as they are.

| | Version 0.2.0 | Version 0.3.0 |
| --- | --- | --- |
| `make.bash` | passes, 139 s | passes |
| `go build cmd/...` | all 21 commands | all 21 commands |
| `go build std cmd` | 743 packages | builds |
| `go vet std cmd` | no findings | no findings |
| `go build std` for each of the 47 platforms Go lists | all build | not run |
| `go build std cmd` for eight of them | all build | not run |
| `go test -short std cmd` | 355 packages pass, 25 fail | not run |
| The 25 on the untouched tree, built the same way | all pass | |

`make.bash` builds the toolchain three times: first with the Go that is
installed, then twice with the compiler it has just built. So the compiler
made from the copies compiled itself and everything after it. The eight platforms are linux/386, linux/arm64,
darwin/amd64, darwin/arm64, windows/amd64, windows/arm64, freebsd/amd64 and
js/wasm; they were built by hand, as the script builds the others.

The 25 packages fail because a test reads Go source as data, or because
its own lines are numbered differently:

- **A line number** of the test's file, or of the package, is compared with
  one written in the test: `log`, `log/slog`, `runtime` (seven tests),
  `runtime/pprof`, `testing`, `cmd/addr2line`, and `cmd/go` where it runs
  the tests of `log`.
- **Comments are read from the source**: `internal/copyright` (the licence
  line), `internal/types/errors` and `runtime/metrics` (doc comments),
  `internal/godebug` (marker comments), `cmd/internal/dwarf` (comments that
  name attributes), and the script tests of `cmd/compile`, `cmd/go`,
  `cmd/link`, `cmd/nm` and `cmd/internal/fuzztest`, which look for a section
  of `go doc` output.
- **The text of a source file is compared** with generated or formatted
  text, searched or hashed: `go/format`, `go/printer`, `cmd/gofmt`,
  `go/types`, `go/build`, `internal/platform`, `runtime` (one test),
  `cmd/compile/internal/typecheck`, `cmd/compile/internal/ssa`, `cmd/go`
  (one test) and `crypto/internal/fips140test`.

The reason was read from the first message of every failing test. As with
gin above, this is not how laconic is used: the originals stay in place,
and they are what is compiled and tested.

**What the run found.** A mirror copy has the syntax tree of its file, and
the test suite checked that on every file of this tree before. The cgo tool
works on the text, and in four layouts the copy of a cgo file was another
program:

- `import"C"` without its space, which the tool turns into
  `import_ "unsafe"`;
- the preamble above a `"C"` entry inside a group of imports was dropped,
  because it is indented;
- the preamble above a group with `"C"` as its only entry was dropped;
- a directive such as `//go:generate` that stood apart from the preamble
  was joined to it, and compiled as C.

The first two stopped `make.bash` at `runtime/cgo`. The other two are not
in Go's tree and were found by trying the layouts the tool accepts. All four
are fixed, and `TestCgoCopyBuilds` compiles a copy in each layout.

One thing cannot be fixed in a copy. A Go file that a program embeds and
reads when it runs is data: 23 `doc.go` files of the vet analyzers, from
which `go vet` takes its help text, and one generator. Without their
comments `go vet` stops as it starts. The script puts those 24 files back.

### Tokens

`gotree.mjs` counts the 6,837 files as Claude Code's `Read` returns a file,
each line with its number in front, in `o200k_base` tokens:

| | Files | Bytes | Bytes saved | Tokens | Tokens, mirror | Tokens saved |
| --- | --- | --- | --- | --- | --- | --- |
| all | 6,837 | 90,058,832 | 39.6% | 38,138,193 | 23,821,913 | 37.5% |
| standard library | 3,747 | 37,311,181 | 37.7% | 15,011,529 | 9,697,306 | 35.4% |
| runtime | 693 | 5,026,779 | 48.6% | 1,815,196 | 954,236 | 47.4% |
| cmd | 1,449 | 29,100,552 | 40.8% | 12,996,355 | 7,584,085 | 41.6% |
| vendored | 948 | 18,620,320 | 38.9% | 8,315,113 | 5,586,286 | 32.8% |
| other than test files | 5,019 | 72,187,573 | 42.9% | 30,752,096 | 18,636,041 | 39.4% |
| test files | 1,818 | 17,871,259 | 26.2% | 7,386,097 | 5,185,872 | 29.8% |

A copy has half the lines of its file, 1,548,385 against 2,896,923, and
`Read` puts a number in front of each. With the 160-byte lines of version
0.2.0 it had a fifth, and 41.2% of the tokens were saved; with one line to
a declaration, as copies were at first, a seventh and 42.1%. So a line to
a statement costs 3.7 points of a whole read here. What it is for is under
[What a call returns](#what-a-call-returns): a search, and a read of a
part. The lines that are still long are string literals, which cannot be
broken: 3% of the copies' bytes are on lines over 500 bytes, the longest
the 1.4 MB of time zone data in `time/tzdata`.

**As Claude counts.** Everything from here to the end of this section was
counted with the copies of version 0.2.0 and earlier. No session has read
the copies of version 0.3.0.

Claude counts more tokens than `o200k_base`, and more
for a copy than for a file, so the saving is smaller than the table has it.
In Claude Code 2.1.358, a Haiku 5.5 session read 31 of these files whole:
picked at random among the files of 1.5 to 30 KB, 258 KB as they are and
156 KB as copies. The tokens are the size of the context at the end, less
that of a session that read nothing.

| | Files | Through the plugin | Saved |
| --- | --- | --- | --- |
| `o200k_base` | 93,688 | 52,860 | 43.6% |
| Claude, in a Haiku 5.5 session | 143,857 | 100,449 | 30.2% |

The count through the plugin includes what the plugin says: a note at the
start of the session and a line with each read, which names the copy.

The same 31 files read through version 0.1.1 came to 100,440 tokens. Its
copies had one line to a declaration and its note with each read was
longer: the line breaks cost what the shorter note saves. An earlier sample
of 31 files, 305 KB, saved 33.8% through 0.1.1 (168,981 tokens to
111,918), and six of those files came to 33% to 34% on Haiku 5.5,
Sonnet 5.6 and Fable 5.2 alike. So a sample of this size places the saving
within a few points, and the model makes no difference.

In this sample Claude counted 1.54 times the `o200k_base` tokens of a file
and 1.90 times those of a copy. Carried over to the whole tree by those two
numbers, with the `o200k_base` counts of the copies of 0.2.0 (the second
number is not known for the copies of 0.3.0, so nothing is carried over
for them):

| | Files | Tokens | Through the plugin | Saved |
| --- | --- | --- | --- | --- |
| All of `src/` | 6,837 | 58.6 M | 42.6 M | 27% |
| `runtime` | 693 | 2.8 M | 1.7 M | 39% |
| other than test files | 5,019 | 47.2 M | 33.3 M | 29% |
| test files | 1,818 | 11.3 M | 9.3 M | 18% |
| copy up to 40 KiB | 6,653 | 31.0 M | 21.4 M | 31% |
| copy over 40 KiB | 184 | 27.6 M | 21.2 M | 23% |

- **Every file is served as a copy now.** Version 0.1.1 served the 183
  files whose copy is over 40 KiB as they are, because such a copy could
  only be paged by line numbers that meant nothing in the real file. They
  are 2.7% of the files and 47% of the tokens, and the tree as a whole came
  to 17% fewer tokens then. By their names 69 of them are generated code,
  tables or vendored (`opGen.go`, the `rewrite*.go` files,
  `zerrors_windows.go`); `runtime/proc.go` is among the rest. The two
  ratios come from files of ordinary size, so the figure for these is the
  least certain in the table.
- **An average file** whose copy is up to 40 KiB is 4,650 tokens as it is
  and 3,220 as a copy. The median is 1,960 and 1,230.
- **For about 280 small files the plugin costs tokens.** Their copy and
  the line that comes with it are not smaller than the file; most are
  under 600 bytes. Together they cost 12,000 tokens more.

**In money.** What a read costs depends on what follows it. Claude Code
writes what it reads to the prompt cache, at twice the price of input, and
every later request of the session reads it back at the cache price. For
1,000 whole-file reads of average size, at the prices of December 2026 in
dollars per million tokens:

| | Input | Cache read | Saved if nothing follows | 20 requests follow | 50 follow |
| --- | --- | --- | --- | --- | --- |
| Fable 5.2 | 8.00 | 0.20 | $23 | $29 | $37 |
| Opus 5.6 | 4.00 | 0.20 | $11 | $17 | $26 |
| Sonnet 5.6 | 2.00 | 0.10 | $6 | $9 | $13 |
| Haiku 5.5 | 0.10 | 0.01 | $0.29 | $0.57 | $1.00 |

That is three tenths of what those reads cost: $74 to $121 on Fable 5.2,
$0.93 to $3.26 on Haiku 5.5. Haiku 5.5 costs five times as much per token
once a prompt passes 100,000 tokens. With the 25,000 tokens a session
starts with, 16 average files fit under that line as they are, and 23 as
copies.

This is the cost of reading whole files and nothing else. Reads of a part
of a file and searches with `Grep` are served from the copies as well,
since version 0.2.0; what those return is under
[What a call returns](#what-a-call-returns), and what a whole task cost
with and without the plugin is in the main README.

## What stands out

- **A copy is cheaper to search than its file, and costs a little more a
  call to read in part.** That is new in version 0.3.0. With the filled
  lines of 0.2.0 a search cost twice a search of the real files, and a
  call for some lines two to four times as much.
- **A whole read pays for it,** four to six points: 33% saved on chi and
  fzf where filled lines saved 37% to 39%, and 37.5% on Go's tree where
  they saved 41.2%. The text is no larger; there are more line numbers.
- **A line of a mirror copy is a statement.** The longest lines left are
  string literals and lists of values: 2,761 bytes in fzf, 1,155 in caddy,
  289 in gin, and with short names the line that lists them. With one line
  to a declaration the longest was a function of 47,163 bytes, and 13% to
  41% of mirror bytes sat on lines over 2,000 bytes.
- **Short names save few tokens.** They take 8 to 13 more points off the
  bytes but about 2 off the tokens.
- **Test files gain least.** They hold few comments and many string
  literals. Without them the saving is 32% to 46%.
