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

Run on 2026-12-25 at the commit that made copies break long lines, with
Go 1.27.5 on Linux, 4 cores of a 2.1 GHz Xeon. The raw numbers are in [results.json](results.json). In every
table the figure in brackets is with short names on.

### Size

| | gin | caddy | fzf |
| --- | --- | --- | --- |
| Files mirrored | 103 of 103 | 437 of 437 | 92 of 92 |
| Bytes saved | 27.8% (35.6%) | 38.7% (46.2%) | 31.3% (44.6%) |
| Tokens, originals | 201,900 | 1,202,336 | 323,318 |
| Tokens, mirror | 148,843 (144,671) | 768,431 (744,794) | 226,166 (219,968) |
| Tokens saved | 26.3% (28.3%) | 36.1% (38.1%) | 30.0% (32.0%) |
| Tokens saved, files other than `_test.go` | 43.5% (45.5%) | 45.8% (48.2%) | 31.9% (33.9%) |
| Tokens saved by removing comments only | 14.3% | 23.6% | 14.4% |
| Restore tables, compared with the originals | 50% (68%) | 57% (76%) | 58% (89%) |
| Lines in the mirror | 4,575 (4,330) | 25,961 (24,394) | 5,936 (5,225) |
| Longest mirror line, bytes | 403 (1,005) | 1,229 (1,687) | 2,761 (12,460) |
| Mirror bytes on lines over 2,000 bytes | 0.0% (0.0%) | 0.0% (0.0%) | 0.4% (3.1%) |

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
| `init`, seconds | 0.24 (0.25) | 1.03 (1.20) | 0.34 (0.37) |
| `init`, peak memory | 20 MB | 20 MB | 48 MB |
| `sync` with nothing to do, seconds | 0.02 | 0.04 | 0.02 |
| `verify`, seconds | 0.01 | 0.04 | 0.02 |
| `sync` after an edit to every copy, seconds | 0.60 (0.75) | 2.95 (3.73) | 0.86 (1.05) |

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
| Mirrored | 11,500, with 38.7% fewer bytes |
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
| all | 6,837 | 90,058,832 | 39.9% | 38,138,193 | 22,439,186 | 41.2% |
| standard library | 3,747 | 37,311,181 | 38.1% | 15,011,529 | 9,217,804 | 38.6% |
| runtime | 693 | 5,026,779 | 49.0% | 1,815,196 | 890,260 | 51.0% |
| cmd | 1,449 | 29,100,552 | 41.2% | 12,996,355 | 6,881,108 | 47.1% |
| vendored | 948 | 18,620,320 | 39.1% | 8,315,113 | 5,450,014 | 34.5% |
| other than test files | 5,019 | 72,187,573 | 43.2% | 30,752,096 | 17,535,283 | 43.0% |
| test files | 1,818 | 17,871,259 | 26.7% | 7,386,097 | 4,903,903 | 33.6% |

A copy has a fifth of the lines, 613,345 against 2,896,923, so it also has
a fifth of the line numbers. With one line to a declaration it was a
seventh, and 42.1% of the tokens were saved: breaking long lines costs 0.9
points here. The lines that are still long are string literals, which
cannot be broken: 3% of the copies' bytes are on lines over 500 bytes, the
longest the 1.4 MB of time zone data in `time/tzdata`.

**As Claude counts.** Claude counts more tokens than `o200k_base`, and more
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
numbers:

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
since version 0.2.0; what a whole task costs with and without the plugin
is in the main README.

## What stands out

- **Lines of a mirror copy are short enough to read and search.** A
  declaration starts a line, and a line is broken once it has reached 160
  bytes, where a statement ends or after a comma. The longest lines left
  are string literals and expressions with neither: 2,761 bytes in fzf,
  1,229 in caddy, 403 in gin, and with short names the line that lists
  them. With one line to a declaration the longest was a function of
  47,163 bytes, and 13% to 41% of mirror bytes sat on lines over 2,000
  bytes; breaking them costs 0.1 points of the token saving.
- **Short names save few tokens.** They take 8 to 13 more points off the
  bytes but about 2 off the tokens.
- **Test files gain least.** They hold few comments and many string
  literals. Without them the saving is 32% to 46%.
