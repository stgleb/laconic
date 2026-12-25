# Benchmark on outside projects

`bench.py` runs laconic on three popular Go projects, each pinned to a
commit, and measures size, speed, edits and whether the mirror is still the
same program. `gotree.sh` asks the last question of a much larger body of
code, [Go's own tree](#gos-own-tree), and that section also has token
counts as Claude makes them.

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

## Results

Run on 2026-12-25 at the commit that added the Claude Code plugin, with
Go 1.27.5 on Linux, 4 cores of a 2.1 GHz Xeon. The raw numbers are in [results.json](results.json). In every
table the figure in brackets is with short names on.

### Size

| | gin | caddy | fzf |
| --- | --- | --- | --- |
| Files mirrored | 103 of 103 | 437 of 437 | 92 of 92 |
| Bytes saved | 28.0% (35.8%) | 38.8% (46.3%) | 31.5% (44.7%) |
| Tokens, originals | 201,900 | 1,202,336 | 323,318 |
| Tokens, mirror | 148,579 (144,285) | 768,343 (744,216) | 225,864 (219,665) |
| Tokens saved | 26.4% (28.5%) | 36.1% (38.1%) | 30.1% (32.1%) |
| Tokens saved, files other than `_test.go` | 43.5% (45.5%) | 45.8% (48.2%) | 32.0% (33.9%) |
| Tokens saved by removing comments only | 14.3% | 23.6% | 14.4% |
| Restore tables, compared with the originals | 50% (68%) | 57% (76%) | 58% (89%) |
| Lines in the mirror | 2,532 (2,608) | 15,138 (15,527) | 2,808 (2,886) |
| Longest mirror line, bytes | 11,196 (11,114) | 17,636 (16,500) | 47,163 (29,904) |
| Mirror bytes on lines over 2,000 bytes | 12.8% (11.3%) | 22.2% (16.4%) | 40.8% (34.7%) |

Tokens are counted with OpenAI's `o200k_base` encoding (`count.mjs`), which
runs offline. They are not Claude's counts, so they do not compare directly
with the figures in the main README. `cl100k_base` gives savings within one
point of these. Where both were measured, on [Go's own tree](#tokens),
Claude counted half as many tokens again for a file and three quarters more
for a copy, so the saving came out smaller than `o200k_base` has it.

"Removing comments only" is the original printed by `go/printer` without its
comments (`stripc`). What the mirror saves beyond that comes from layout.

Every mirror copy restored to its original, and none came out larger.

### Speed

| | gin | caddy | fzf |
| --- | --- | --- | --- |
| `init`, seconds | 0.20 (0.22) | 0.92 (1.01) | 0.29 (0.33) |
| `init`, peak memory | 18 MB | 20 MB | 48 MB |
| `sync` with nothing to do, seconds | 0.01 | 0.04 | 0.02 |
| `verify`, seconds | 0.01 | 0.04 | 0.01 |
| `sync` after an edit to every copy, seconds | 0.54 (0.66) | 2.71 (3.21) | 0.74 (0.89) |

Each time is the median of five runs, except the last row, which is one run.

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

Every original changed by one or two lines and nothing else.

For **append**, all 632 files gained two lines: a blank line and the
function.

For **body**, 158 of the 230 files gained one line. In 51 the `return` had a
blank line above it, and the new statement got a blank line on both sides.
In 21 one line was replaced instead: the edited function was written on one
line and stays on one.

### The mirror as the program

Every Go file is replaced by its mirror copy (short names off), and the
project is built, vetted and tested next to an untouched copy.

| | gin | caddy | fzf |
| --- | --- | --- | --- |
| Mirror builds, passes `go vet` | yes | yes | yes |
| Tests as cloned: pass, fail, skip | 742, 2, 2 | 3040, 7, 24 | 350, 0, 5 |
| Tests on the mirror: pass, fail, skip | 732, 12, 2 | 3040, 7, 24 | 350, 0, 5 |
| Tests with a different outcome | 10 | 0 | 0 |

The ten gin tests read their own `.go` files while they run: five serve
`gin.go` and look for a line of it in the response, five check the stack
trace of a panic, which quotes source lines. They fail because the file on disk
is the mirror copy, which is not how laconic is used: the originals stay in
place and are what gets compiled.

The tests that fail in both trees fail for reasons of the machine: one gin
test expects not to run as root, and caddy's proxy-protocol integration
tests do not get the network they need.

Caddy's integration tests are not steady on this machine.
`TestACMEServerWithDefaults` failed in both trees in this run and passed in
earlier ones. In other runs `TestReverseProxySNIPlaceHolder` failed once,
and `TestH2ListenerWithTLS` once, in the untouched tree only.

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

Run on 2026-12-25 on Go 1.27.5, on the machine above.

### The mirror

| | |
| --- | --- |
| Go files in the tree | 11,516, 100.5 MB |
| Mirrored | 11,500, with 38.9% fewer bytes |
| Served unchanged | 16 |
| `init` | 18 s |
| `verify` | 1 s; every copy restores to its original |
| The plugin's hook at the start of a session, mirror up to date | 0.5 s |
| The plugin's hook on `Read` of a Go file | 0.5 s |

The 16 are inputs to compiler tests that are wrong on purpose, such as a
string left open, and do not scan.

Each call of a hook looks at every file of the repository to see whether it
changed. That is where the time of the last two rows goes; in fzf, with 92
Go files, the same two calls take 0.02 s.

### Go built from its mirror

The copies of the 6,837 Go files under `src/`, outside `testdata`, take the
place of the files: 90.1 MB become 54.0 MB, and 2,896,923 lines become
406,317. Files under `testdata` are input to tests and stay as they are.

| | |
| --- | --- |
| `make.bash` | passes, 139 s |
| `go build cmd/...` | all 21 commands |
| `go build std cmd` | 743 packages |
| `go vet std cmd` | no findings |
| `go build std` for each of the 47 platforms Go lists | all build |
| `go build std cmd` for eight of them | all build |
| `go test -short std cmd` | 355 packages pass, 25 fail |
| The 25 on the untouched tree, built the same way | all pass |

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
| all | 6,837 | 90,058,832 | 40.1% | 38,138,193 | 22,073,833 | 42.1% |
| standard library | 3,747 | 37,311,181 | 38.2% | 15,011,529 | 9,095,543 | 39.4% |
| runtime | 693 | 5,026,779 | 49.0% | 1,815,196 | 878,687 | 51.6% |
| cmd | 1,449 | 29,100,552 | 41.3% | 12,996,355 | 6,737,585 | 48.2% |
| vendored | 948 | 18,620,320 | 39.3% | 8,315,113 | 5,362,018 | 35.5% |
| other than test files | 5,019 | 72,187,573 | 43.3% | 30,752,096 | 17,257,282 | 43.9% |
| test files | 1,818 | 17,871,259 | 26.9% | 7,386,097 | 4,816,551 | 34.8% |
| copy served | 6,654 | 53,677,977 | 44.4% | 20,197,956 | 11,147,519 | 44.8% |
| copy over the limit | 183 | 36,380,855 | 33.7% | 17,940,237 | 10,926,314 | 39.1% |
| as the plugin serves them | 6,837 | 90,058,832 | 26.4% | 38,138,193 | 29,087,756 | 23.7% |

"Copy over the limit" are the files whose copy is larger than 40 KiB, which
the plugin serves as they are; "as the plugin serves them" counts the file
itself for those. A copy has a seventh of the lines, so it also has a
seventh of the line numbers, which is why more tokens are saved here than
bytes.

**As Claude counts.** Claude counts more tokens than `o200k_base`, and more
for a copy than for a file, so the saving is smaller than the table has it.
In Claude Code 2.1.358, sessions read 31 of these files whole: files picked
at random across sizes among those the plugin serves compact, 305 KB as
they are and 181 KB as copies. The tokens are the size of the context at
the end, less that of a session that read nothing.

| | Files | Through the plugin | Saved |
| --- | --- | --- | --- |
| `o200k_base` | 112,631 | 61,247 | 45.6% |
| Claude, in a Haiku 5.5 session | 168,981 | 111,918 | 33.8% |

Six files read the same way came to 29,682 and 19,957 tokens on Haiku 5.5,
and to 29,658 and 19,657 on both Sonnet 5.6 and Fable 5.2: 33% to 34%
saved on each. The count through the plugin includes what the plugin says:
a note at the start of the session and one with each read, of about 110
tokens.

So Claude counted 1.50 times the `o200k_base` tokens of a file and 1.77
times those of a copy. Carried over to the whole tree by those two numbers:

| | Files | Tokens | Through the plugin | Saved |
| --- | --- | --- | --- | --- |
| Copy served | 6,654 | 30.3 M | 20.4 M | 32.5% |
| of these, `runtime` | 691 | 2.5 M | 1.5 M | 39% |
| of these, other than test files | 4,890 | 22.9 M | 14.6 M | 36% |
| of these, test files | 1,764 | 7.4 M | 5.8 M | 21% |
| Copy over the limit, file served as it is | 183 | 26.9 M | 26.9 M | none |
| All of `src/` | 6,837 | 57.2 M | 47.4 M | 17% |

- **A few large files hold half the tokens.** The 183 files over the limit
  are 2.7% of the files and 47% of the tokens. By their names 69 of them,
  with 17.7 M tokens, are generated code, tables or vendored
  (`opGen.go`, the `rewrite*.go` files, `zerrors_windows.go`), which an
  agent has little reason to read whole; `runtime/proc.go` is among the
  rest. With every copy served, the tree would come to 39.8 M tokens,
  30.5% fewer.
- **An average served file** is 4,550 tokens as it is and 3,070 as a copy.
  The median is 1,910 and 1,240.
- **For 919 small files the plugin costs tokens.** Their copy and its note
  are not smaller than the file; most are under 400 bytes. Together they
  cost 49,000 tokens more.

**In money.** What a read costs depends on what follows it. Claude Code
writes what it reads to the prompt cache, at twice the price of input, and
every later request of the session reads it back at the cache price. For
1,000 whole-file reads of average size, at the prices of December 2026 in
dollars per million tokens:

| | Input | Cache read | Saved if nothing follows | 20 requests follow | 50 follow |
| --- | --- | --- | --- | --- | --- |
| Fable 5.2 | 8.00 | 0.20 | $24 | $30 | $39 |
| Opus 5.6 | 4.00 | 0.20 | $12 | $18 | $27 |
| Sonnet 5.6 | 2.00 | 0.10 | $6 | $9 | $13 |
| Haiku 5.5 | 0.10 | 0.01 | $0.30 | $0.59 | $1.04 |

That is a third of what those reads cost: $73 to $118 on Fable 5.2, $0.91
to $3.19 on Haiku 5.5. Haiku 5.5 costs five times as much per token once a
prompt passes 100,000 tokens. With the 25,000 tokens a session starts
with, 16 average files fit under that line as they are, and 24 as copies.

This is the cost of reading whole files and nothing else. In the sessions
the main README describes, agents looked at large files by ranges of lines
and with `Grep`, and neither is served from the mirror.

## What stands out

- **A line of a mirror copy is one top-level declaration.** The longest
  are single functions: 47,163 bytes for `Loop` in fzf's `src/terminal.go`,
  17,636 in caddy, 11,196 in gin. Between 13% and 41% of mirror bytes sit on
  lines longer than 2,000 bytes. An earlier format joined declarations with
  `;`; then it was 82% to 92%, the longest line was 175,229 bytes, and the
  token saving was 0.2 to 0.6 points lower.
- **Short names save few tokens.** They take 8 to 13 more points off the
  bytes but about 2 off the tokens.
- **Test files gain least.** They hold few comments and many string
  literals. Without them the saving is 32% to 46%.
