#!/usr/bin/env python3
"""Run laconic on outside Go projects and measure what it does.

    python3 bench/bench.py [-w DIR] [--skip-tests] [project ...]

For each project, with short names off and on:
  size    bytes and tokens of the originals against the mirror copies
  speed   init, a sync and a verify with nothing to do
  edits   change every mirror copy, sync, and look at the originals
and, with short names off, unless --skip-tests:
  tests   build, vet and test the project with every Go file replaced by
          its mirror copy, against the same on the project as cloned

Everything is written under DIR (default: laconic-bench in the system temp
folder); results.json there holds the numbers, and a summary is printed.
Needs go, git, node and npm.
"""
import argparse, json, os, re, shutil, statistics, subprocess, tempfile, time

# Pinned so a run can be repeated.
PROJECTS = {
    "gin": ("https://github.com/gin-gonic/gin", "78e23777fec1b94abebc532c7738e2ad24041dcc"),
    "caddy": ("https://github.com/caddyserver/caddy", "5d7ae8cad6598afddddab8fe68dcae058d67b0d6"),
    "fzf": ("https://github.com/junegunn/fzf", "1ae21f2e1d85d7a9f1065bb4f2ac1ab38df90c45"),
}
RUNS = 5  # timings are the median of this many
LONG = 2000  # a line longer than this many bytes counts as long
COPY_EXT = ".lc"  # the ending laconic gives the name of a mirror copy
HERE = os.path.dirname(os.path.abspath(__file__))
MODES = (("plain", False), ("short", True))


def sh(cmd, cwd, check=True):
    p = subprocess.run(cmd, cwd=cwd, shell=isinstance(cmd, str), capture_output=True, text=True)
    if check and p.returncode != 0:
        raise SystemExit(f"{cmd} in {cwd}: exit {p.returncode}\n{p.stdout}\n{p.stderr}")
    return p


def timed(args, cwd):
    """Run once; return (seconds, peak memory in MB, output, exit code)."""
    start = time.perf_counter()
    p = subprocess.Popen(args, cwd=cwd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    out = p.stdout.read()
    _, status, usage = os.wait4(p.pid, 0)
    p.returncode = os.waitstatus_to_exitcode(status)
    return time.perf_counter() - start, usage.ru_maxrss / 1024, out, p.returncode


def setup(work, names):
    """Build the tools, install the tokenizer and fetch the projects."""
    os.makedirs(f"{work}/bin", exist_ok=True)
    root = os.path.dirname(HERE)
    sh(["go", "build", "-o", f"{work}/bin/laconic", "./cmd/laconic"], root)
    sh(["go", "build", "-o", f"{work}/bin/stripc", "./bench/stripc"], root)
    os.makedirs(f"{work}/tok", exist_ok=True)
    for f in ("count.mjs", "package.json"):
        shutil.copyfile(f"{HERE}/{f}", f"{work}/tok/{f}")
    if not os.path.isdir(f"{work}/tok/node_modules"):
        sh("npm install --silent", f"{work}/tok")
    for name in names:
        url, commit = PROJECTS[name]
        src = f"{work}/src/{name}"
        if not os.path.isdir(src):
            os.makedirs(src)
            sh(f"git init -q . && git fetch -q --depth 1 {url} {commit} && git checkout -q FETCH_HEAD", src)
        sh("go mod download", src)


def reset(src, short):
    sh("git checkout -q . && git clean -fdxq", src)
    with open(f"{src}/laconic.json", "w") as f:
        json.dump({"plugins": ["go"], "shortNames": short}, f)


def state_of(src):
    with open(f"{src}/.laconic/state.json") as f:
        return json.load(f)


def read(path):
    with open(path, "rb") as f:
        return f.read()


def numstat(src):
    """How many Go files changed against HEAD by each "+added/-deleted"."""
    dist = {}
    for line in sh("git diff --numstat -- '*.go'", src).stdout.splitlines():
        added, deleted, _ = line.split("\t")
        key = f"+{added}/-{deleted}"
        dist[key] = dist.get(key, 0) + 1
    return dist


def unformatted(src, files):
    return set(sh(["gofmt", "-l", *files], src, check=False).stdout.split())


def build_vet(src):
    return sh("go build ./... && go vet ./...", src, check=False).returncode


def measure(work, name, short):
    """Size, tokens and speed of one project in one mode."""
    lac, src = f"{work}/bin/laconic", f"{work}/src/{name}"
    reset(src, short)
    r = {}
    secs, peak = [], []
    for _ in range(RUNS):
        shutil.rmtree(f"{src}/.laconic", ignore_errors=True)
        sec, mb, out, code = timed([lac, "init"], src)
        assert code == 0, out
        secs.append(sec)
        peak.append(mb)
    r["init_s"] = round(statistics.median(secs), 3)
    r["init_peak_mb"] = round(max(peak), 1)
    for cmd in ("sync", "verify"):
        secs = []
        for _ in range(RUNS):
            sec, _, out, code = timed([lac, cmd], src)
            assert code == 0, out
            secs.append(sec)
        r[f"{cmd}_s"] = round(statistics.median(secs), 3)
    state = state_of(src)
    files = sorted(k for k, e in state.items() if e["status"] == "mirrored")
    r["files"] = len(state)
    r["mirrored"] = len(files)
    r["unmirrored"] = {k: e.get("reason") for k, e in state.items() if e["status"] != "mirrored"}
    r["orig_bytes"] = sum(state[k]["origBytes"] for k in files)
    r["mirror_bytes"] = sum(state[k]["minBytes"] for k in files)
    r["table_bytes"] = sum(os.path.getsize(f"{src}/.laconic/map/{k}.map") for k in files)
    r["not_smaller"] = [k for k in files if state[k]["minBytes"] >= state[k]["origBytes"]]
    r["orig_lines"] = sum(read(f"{src}/{k}").count(b"\n") for k in files)
    lines = [len(l) for k in files for l in read(f"{src}/.laconic/mirror/{k}{COPY_EXT}").split(b"\n")]
    r["mirror_lines"] = len(lines) - len(files)
    r["longest_line"] = max(lines)
    r["bytes_on_long_lines_pct"] = round(100 * sum(n for n in lines if n > LONG) / sum(lines), 1)
    code = [k for k in files if not k.endswith("_test.go")]
    sets = {
        "orig": [f"{src}/{k}" for k in files],
        "mirror": [f"{src}/.laconic/mirror/{k}{COPY_EXT}" for k in files],
        "orig_nontest": [f"{src}/{k}" for k in code],
        "mirror_nontest": [f"{src}/.laconic/mirror/{k}{COPY_EXT}" for k in code],
    }
    if not short:
        # For comparison: the originals with only their comments removed.
        bare = f"{work}/nocomments/{name}"
        shutil.rmtree(bare, ignore_errors=True)
        subprocess.run([f"{work}/bin/stripc", src, bare], input="\n".join(files), text=True, check=True)
        sets["nocomments"] = [f"{bare}/{k}" for k in files]
    p = subprocess.run(["node", f"{work}/tok/count.mjs"], input=json.dumps(sets), capture_output=True, text=True, check=True)
    r["tokens"] = json.loads(p.stdout)
    return r, files


def edit(work, name, short, files, kind):
    """Edit mirror copies, sync, and report what happened to the originals.

    append: a new function at the end of every copy.
    body:   a statement before the first "return nil}" of every copy that has one.
    """
    lac, src = f"{work}/bin/laconic", f"{work}/src/{name}"
    reset(src, short)
    sh([lac, "init"], src)
    before = unformatted(src, files)
    edited = 0
    for i, rel in enumerate(files):
        path = f"{src}/.laconic/mirror/{rel}{COPY_EXT}"
        old = read(path)
        if kind == "append":
            new = old.rstrip(b"\n") + b"\nfunc laconicBenchProbe%d()int{return 1}\n" % i
        else:
            new = old.replace(b"return nil}", b"_=0;return nil}", 1)
        if new != old:
            with open(path, "wb") as f:
                f.write(new)
            edited += 1
    sec, _, out, code = timed([lac, "sync"], src)
    return {
        "edited": edited,
        "sync_s": round(sec, 3),
        "sync_exit": code,
        "merged": out.count("merged from mirror:"),
        "warnings": [l for l in out.splitlines() if l.startswith("warning:")],
        "lines_changed": numstat(src),
        "no_longer_gofmt": sorted(unformatted(src, files) - before),
        "build_vet_exit": build_vet(src),
        "verify_exit": sh([lac, "verify"], src, check=False).returncode,
    }


def go_test(cwd):
    """Outcome of every test and package: {"package:test": pass|fail|skip}."""
    p = sh("go test -json -count=1 -timeout 20m ./...", cwd, check=False)
    res = {}
    for line in p.stdout.splitlines():
        try:
            e = json.loads(line)
        except ValueError:
            continue
        if e.get("Action") in ("pass", "fail", "skip"):
            # Subtests named after a temp folder differ from run to run.
            key = re.sub(r"\d{6,}", "N", e["Package"] + ":" + e.get("Test", "<package>"))
            res[key] = e["Action"]
    return res


def tests(work, name):
    """Build, vet and test the project as cloned and as its mirror."""
    lac, src = f"{work}/bin/laconic", f"{work}/src/{name}"
    sh("git checkout -q . && git clean -fdxq", src)
    trees = f"{work}/trees/{name}"
    shutil.rmtree(trees, ignore_errors=True)
    # The same folder name in both, so tests that look at their path agree.
    orig, mirror = f"{trees}/orig/{name}", f"{trees}/mirror/{name}"
    for tree in (orig, mirror):
        shutil.copytree(src, tree, ignore=shutil.ignore_patterns(".git"))
    with open(f"{mirror}/laconic.json", "w") as f:
        json.dump({"plugins": ["go"], "shortNames": False}, f)
    sh(f"git init -q . && {lac} init", mirror)  # laconic wants a repository
    replaced = 0
    for rel, e in state_of(mirror).items():
        if e["status"] == "mirrored":
            shutil.copyfile(f"{mirror}/.laconic/mirror/{rel}{COPY_EXT}", f"{mirror}/{rel}")
            replaced += 1
    for extra in (".laconic", ".git"):
        shutil.rmtree(f"{mirror}/{extra}")
    os.remove(f"{mirror}/laconic.json")
    r = {"replaced": replaced}
    outcome = {}
    for label, tree in (("orig", orig), ("mirror", mirror)):
        outcome[label] = go_test(tree)
        r[label] = {
            "build_exit": sh("go build ./...", tree, check=False).returncode,
            "vet_exit": sh("go vet ./...", tree, check=False).returncode,
            **{k: sum(1 for v in outcome[label].values() if v == k) for k in ("pass", "fail", "skip")},
        }
    a, b = outcome["orig"], outcome["mirror"]
    r["differ"] = {k: [a.get(k), b.get(k)] for k in sorted(set(a) | set(b)) if a.get(k) != b.get(k)}
    r["fail_in_both"] = sorted(k for k in a if a[k] == "fail" and b.get(k) == "fail")
    return r


def pct(before, after):
    return f"{100 * (before - after) / before:.1f}%"


def report(res):
    names = list(res)
    rows = [["", *names]]

    def row(label, cell):
        rows.append([label, *(cell(res[n]) for n in names)])

    def both(cell):
        return lambda r: f"{cell(r['plain'])} ({cell(r['short'])})"

    def saved(a, b, kind="o200k"):
        return lambda m: pct(m["tokens"][a][kind], m["tokens"][b][kind])

    def changed(kind):
        return lambda m: ", ".join(f"{k}: {v}" for k, v in sorted(m[kind]["lines_changed"].items()))

    row("Go files / lines", lambda r: f"{r['plain']['files']} / {r['plain']['orig_lines']}")
    row("Files mirrored", both(lambda m: m["mirrored"]))
    row("Bytes saved", both(lambda m: pct(m["orig_bytes"], m["mirror_bytes"])))
    row("Tokens saved, o200k", both(saved("orig", "mirror")))
    row("Tokens saved, cl100k", both(saved("orig", "mirror", "cl100k")))
    row("Tokens saved, non-test files", both(saved("orig_nontest", "mirror_nontest")))
    row("Tokens saved by removing comments only", lambda r: saved("orig", "nocomments")(r["plain"]))
    row("Restore tables, bytes", both(lambda m: m["table_bytes"]))
    row("Mirror lines", both(lambda m: m["mirror_lines"]))
    row("Longest mirror line, bytes", both(lambda m: m["longest_line"]))
    row(f"Mirror bytes on lines over {LONG}", both(lambda m: f"{m['bytes_on_long_lines_pct']}%"))
    row("init, s", both(lambda m: m["init_s"]))
    row("init peak memory, MB", both(lambda m: m["init_peak_mb"]))
    row("sync with nothing to do, s", both(lambda m: m["sync_s"]))
    row("verify, s", both(lambda m: m["verify_s"]))
    for kind in ("append", "body"):
        row(f"{kind}: copies edited / merged", both(lambda m: f"{m[kind]['edited']} / {m[kind]['merged']}"))
        row(f"{kind}: sync, s", both(lambda m: m[kind]["sync_s"]))
        row(f"{kind}: warnings", both(lambda m: len(m[kind]["warnings"])))
        row(f"{kind}: files by lines changed", lambda r: changed(kind)(r["plain"]))
        row(f"{kind}: originals build and vet", both(lambda m: "yes" if m[kind]["build_vet_exit"] == 0 else "NO"))
    if all("tests" in res[n] for n in names):
        for label in ("orig", "mirror"):
            row(f"{label}: build / vet exit", lambda r: f"{r['tests'][label]['build_exit']} / {r['tests'][label]['vet_exit']}")
            row(f"{label}: tests pass / fail / skip", lambda r: " / ".join(str(r["tests"][label][k]) for k in ("pass", "fail", "skip")))
        row("Tests with a different outcome", lambda r: len(r["tests"]["differ"]))
    print("Short names off (on in brackets).\n")
    rows.insert(1, ["---"] * len(rows[0]))
    for cells in rows:
        print("| " + " | ".join(str(c) for c in cells) + " |")


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("-w", "--work", default=os.path.join(tempfile.gettempdir(), "laconic-bench"))
    ap.add_argument("--skip-tests", action="store_true")
    ap.add_argument("projects", nargs="*", metavar="project", help="any of: " + ", ".join(PROJECTS))
    args = ap.parse_args()
    args.projects = args.projects or list(PROJECTS)
    if unknown := [p for p in args.projects if p not in PROJECTS]:
        ap.error(f"unknown project: {', '.join(unknown)}")
    work = os.path.abspath(args.work)
    setup(work, args.projects)
    res = {}
    for name in args.projects:
        print("==", name, flush=True)
        r = res[name] = {"commit": PROJECTS[name][1]}
        for mode, short in MODES:
            r[mode], files = measure(work, name, short)
            r[mode]["append"] = edit(work, name, short, files, "append")
            r[mode]["body"] = edit(work, name, short, files, "body")
        if not args.skip_tests:
            r["tests"] = tests(work, name)
        sh("git checkout -q . && git clean -fdxq", f"{work}/src/{name}")
        with open(f"{work}/results.json", "w") as f:
            json.dump(res, f, indent=1)
    print()
    report(res)


if __name__ == "__main__":
    main()
