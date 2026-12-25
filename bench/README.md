# Benchmark on outside projects

`bench.py` runs laconic on three popular Go projects, each pinned to a
commit, and measures size, speed, edits and whether the mirror is still the
same program.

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
point of these.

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
