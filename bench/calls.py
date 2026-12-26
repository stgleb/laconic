#!/usr/bin/env python3
"""Count what an agent's calls give back, with and without laconic.

    python3 bench/calls.py [-w DIR] [--bin LACONIC] [project ...]

A session is made of calls: a Read of a file or of some of its lines, a
Grep, a look at a change with git. For each project this counts, in
o200k_base tokens, what such a call returns on the files as they are and
through the plugin, whose hooks are run as Claude Code runs them:
  read   every Go file whole; then the longer ones 20, 50 and 200 lines
         at a time. Through the plugin a long file read with no limit
         opens as its outline: that is counted by itself, and all of the
         file is read as an agent gets it, with a limit
  grep   each name the project declares: the lines that match, and the
         same with two lines around each, laid out as the plugin lays
         them out
  diff   `git show` of the last 40 commits that change Go files, and what
         reading the copies of the changed files would take in its place

Text is laid out as the tools lay it out: a number and a tab in front of
every line of a Read, ripgrep's path:line: in front of a match.

Everything is written under DIR (default: laconic-calls in the system temp
folder); calls.json there holds the numbers, and a summary is printed.
--bin measures another build of laconic than this checkout's, such as an
earlier release. Needs go, git, rg, node and npm.
"""
import argparse, json, os, random, re, shutil, subprocess, tempfile

# Pinned so a run can be repeated.
PROJECTS = {
    "chi": ("https://github.com/go-chi/chi", "7a71d40988a63728d8a700c0667325ed29fd3933"),
    "fzf": ("https://github.com/junegunn/fzf", "1ae21f2e1d85d7a9f1065bb4f2ac1ab38df90c45"),
}
DEPTH = 400  # commits fetched: the diffs need some history
COMMITS = 40  # how many of them are shown
PARTS = (20, 50, 200)  # lines asked of a file in one call
LONG = 300  # a file with fewer lines is not read in part
NAMES = 300  # searches, at most
HEAD = 250  # lines of a result that Claude Code's Grep gives
HERE = os.path.dirname(os.path.abspath(__file__))


def sh(cmd, cwd, check=True, **kw):
    p = subprocess.run(cmd, cwd=cwd, shell=isinstance(cmd, str), capture_output=True, text=True, errors="replace", **kw)
    if check and p.returncode != 0:
        raise SystemExit(f"{cmd} in {cwd}: exit {p.returncode}\n{p.stdout}\n{p.stderr}")
    return p


def setup(work, names, binary):
    """Build laconic, install the tokenizer and fetch the projects."""
    os.makedirs(f"{work}/bin", exist_ok=True)
    if binary:
        shutil.copyfile(binary, f"{work}/bin/laconic")
        os.chmod(f"{work}/bin/laconic", 0o755)
    else:
        sh(["go", "build", "-o", f"{work}/bin/laconic", "./cmd/laconic"], os.path.dirname(HERE))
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
            sh(f"git init -q . && git fetch -q --depth {DEPTH} {url} {commit} && git checkout -q FETCH_HEAD", src)
        sh("git checkout -q . && git clean -fdxq", src)


def tokens(work, strings):
    """The o200k_base tokens of each string."""
    return json.loads(sh(["node", "count.mjs"], f"{work}/tok", input=json.dumps(strings)).stdout)


def lines_of(text):
    return text.rstrip("\n").split("\n")


def as_read(lines, first=1):
    """Lines as Read gives them: a number and a tab in front of each. A long
    line comes whole: Read cut one at 2000 characters once, and no longer
    does."""
    return "\n".join(f"{first + i}\t{line}" for i, line in enumerate(lines))


def said(tool, answer):
    """What a hook adds to a call, as the agent gets it."""
    note = answer.get("additionalContext", "")
    return f"\n<system-reminder>\n{tool} hook additional context: {note}\n</system-reminder>" if note else ""


class Plugin:
    """The hooks of one build of laconic, on one project."""

    def __init__(self, work, name):
        self.lac, self.src = f"{work}/bin/laconic", f"{work}/src/{name}"
        self.envfile = f"{work}/env-{name}.sh"  # what Claude Code runs before each shell command
        open(self.envfile, "w").close()
        self.env = dict(os.environ, CLAUDE_PROJECT_DIR=self.src, CLAUDE_ENV_FILE=self.envfile)
        self.env.pop("LACONIC_OFF", None)

    def hook(self, event, session, tool=None, response=None, **tool_input):
        ev = {"cwd": self.src, "session_id": session, "source": "startup"}
        if tool:
            ev.update(tool_name=tool, tool_input=tool_input)
        if response is not None:
            ev["tool_response"] = response
        out = sh([self.lac, "hook", event], self.src, input=json.dumps(ev), env=self.env).stdout
        return json.loads(out).get("hookSpecificOutput", {}) if out.strip() else {}


def reads(work, p, files):
    """Reads of whole files, each for the first time in a conversation, and
    of the longer files in parts, from the first line to the last. A copy has
    fewer lines than its file, so it is read in fewer calls, and each of
    them returns more."""
    whole, ending = [], ""
    for rel in files:
        with open(f"{p.src}/{rel}", encoding="utf8", errors="replace") as f:
            text = copy = f.read()
        h = p.hook("pre-tool-use", "whole", "Read", file_path=f"{p.src}/{rel}")
        outline = None
        if "/.laconic/outline/" in h.get("updatedInput", {}).get("file_path", ""):
            # A long file opens as its outline. All of it is had with a
            # limit, as an agent reads on from an outline.
            with open(h["updatedInput"]["file_path"], encoding="utf8", errors="replace") as f:
                outline = as_read(lines_of(f.read())) + said("PreToolUse:Read", h)
            h = p.hook("pre-tool-use", "whole", "Read", file_path=f"{p.src}/{rel}", limit=2000)
        if path := h.get("updatedInput", {}).get("file_path"):
            with open(path, encoding="utf8", errors="replace") as f:
                copy = f.read()
            ending = path[path.rindex("/.laconic/mirror/") + len("/.laconic/mirror/" + rel) :]
        whole.append({"rel": rel, "file": lines_of(text), "copy": lines_of(copy), "note": said("PreToolUse:Read", h), "outline": outline})
    counts = tokens(work, [s for f in whole for s in (as_read(f["file"]), as_read(f["copy"]) + f["note"])])
    r = {
        "files": len(whole),
        "lines": sum(len(f["file"]) for f in whole),
        "copy_lines": sum(len(f["copy"]) for f in whole),
        "whole": [sum(counts[0::2]), sum(counts[1::2])],
        "not_cheaper": sum(1 for a, b in zip(counts[0::2], counts[1::2]) if b >= a),
    }
    # The files that open as an outline: all of each file, and its outline.
    outlined = [(a, f["outline"]) for f, a in zip(whole, counts[0::2]) if f["outline"]]
    r["outlined"] = [len(outlined), sum(a for a, _ in outlined), sum(tokens(work, [o for _, o in outlined])) if outlined else 0]
    long = [f for f in whole if len(f["file"]) >= LONG]
    r["long_files"] = len(long)
    for limit in PARTS:
        a, b = [], []
        for f in long:
            a += [as_read(f["file"][i : i + limit], i + 1) for i in range(0, len(f["file"]), limit)]
            for i in range(0, len(f["copy"]), limit):
                h = p.hook("pre-tool-use", f"part-{limit}", "Read", file_path=f"{p.src}/{f['rel']}", offset=i + 1, limit=limit)
                b.append(as_read(f["copy"][i : i + limit], i + 1) + said("PreToolUse:Read", h))
        # Tokens and calls, for the files and for their copies.
        r[f"part_{limit}"] = [sum(tokens(work, a)), len(a), sum(tokens(work, b)), len(b)]
    return r, ending


def rg(pattern, where, globs, around):
    """A search as Claude Code's Grep makes it, in content mode."""
    cmd = ["rg", "-n", "--no-heading", "--max-columns", "500", "--sort", "path"]
    for g in globs:
        cmd += ["--glob", g]
    if around:
        cmd += ["-C", str(around)]
    out = sh(cmd + ["-e", pattern, "."], where, check=False).stdout
    return [line.removeprefix("./") for line in out.splitlines()][:HEAD]


def shown(p, sent, pattern, around, lines, where):
    """What the plugin makes of what a search found, given to its hook as
    Claude Code gives it: with paths from the working folder."""
    below = os.path.relpath(where, p.src)
    content = "\n".join(line if line == "--" else f"{below}/{line}" for line in lines)
    tool_input = dict(sent, pattern=pattern, output_mode="content")
    if around:
        tool_input["-C"] = around
    response = {"mode": "content", "numFiles": 0, "filenames": [], "content": content, "numLines": len(lines)}
    h = p.hook("post-tool-use", "grep", "Grep", response, **tool_input)
    return h.get("updatedToolOutput", {}).get("content", content)


def searches(work, p, files, ending):
    """A search for each name declared outside test files, in the files and
    where the plugin sends it. The plugin shows a copy under its file's name,
    and lays the lines out by file."""
    names = set()
    for rel in files:
        if rel.endswith("_test.go"):
            continue
        with open(f"{p.src}/{rel}", encoding="utf8", errors="replace") as f:
            for line in f:
                m = re.match(r"func (?:\([^)]*\) )?(\w+)", line) or re.match(r"type (\w+)", line)
                if m and len(m.group(1)) >= 4:
                    names.add(m.group(1))
    names = sorted(names)
    if len(names) > NAMES:
        names = sorted(random.Random(11).sample(names, NAMES))
    if not names:
        return {"names": 0}
    # Where a search goes does not depend on what it looks for.
    h = p.hook("pre-tool-use", "grep", "Grep", pattern=names[0], path=p.src, glob="*.go", output_mode="content", **{"-n": True})
    sent = h.get("updatedInput", {})
    where, globs = sent.get("path", p.src), (sent.get("glob") or "*.go").split()
    r = {"names": len(names)}
    for around in (0, 2):
        strings = []
        for name in names:
            pattern = rf"\b{name}\b"
            found = "\n".join(rg(pattern, where, globs, around))
            if ending and found:
                found = shown(p, sent, pattern, around, found.split("\n"), where)
            strings += ["\n".join(rg(pattern, p.src, ["*.go"], around)), found]
        counts = tokens(work, strings)
        r[f"around_{around}"] = [sum(counts[0::2]), sum(counts[1::2])]
        r[f"around_{around}_dearer"] = sum(1 for a, b in zip(counts[0::2], counts[1::2]) if b > a)
    return r


def diffs(work, p):
    """The last commits as `git show` prints them, in a plain shell and in
    one that has run what the hook at the start of a session set for it."""
    commits = sh(["git", "log", "--format=%h", "--no-merges", "-n", str(COMMITS), "--", "*.go"], p.src).stdout.split()
    with open(p.envfile) as f:
        filtered = "GIT_CONFIG" in f.read()
    textconv = sh([p.lac, "textconv", os.devnull], p.src, check=False).returncode == 0
    os.makedirs(f"{work}/blob", exist_ok=True)
    plain, compact, again = [], [], []
    for c in commits:
        show = ["git", "show", "--format=", c, "--", "*.go"]
        plain.append(sh(show, p.src).stdout)
        if filtered:
            compact.append(sh(["sh", "-c", '. "$0" && exec "$@"', p.envfile, *show], p.src).stdout)
        if textconv:
            # Without a diff to look at, an agent reads the files it changed.
            read = []
            for rel in sh(["git", "show", "--format=", "--name-only", "--diff-filter=AM", c, "--", "*.go"], p.src).stdout.split():
                with open(f"{work}/blob/f.go", "w", encoding="utf8", errors="replace") as f:
                    f.write(sh(["git", "show", f"{c}:{rel}"], p.src).stdout)
                read.append(as_read(lines_of(sh([p.lac, "textconv", f"{work}/blob/f.go"], p.src).stdout)))
            again.append("\n".join(read))
    r = {"commits": len(commits), "show": [sum(tokens(work, plain)), sum(tokens(work, compact)) if filtered else None]}
    if textconv:
        r["read_again"] = sum(tokens(work, again))
    return r


def report(res):
    def row(label, a, b):
        if b is None:
            print(f"  {label:44s} {a:>10,} {'-':>12s}")
        else:
            print(f"  {label:44s} {a:>10,} {b:>12,}   {b / a:.2f}x")

    for name, r in res.items():
        rd, gr, df = r["read"], r["grep"], r["diff"]
        print(f"{name}: {rd['files']} Go files, {rd['lines']:,} lines; their copies have {rd['copy_lines']:,}")
        print(f"  {'tokens, o200k_base':44s} {'as it is':>10s} {'with laconic':>12s}")
        row("Read, every file whole", *rd["whole"])
        if rd.get("outlined", [0])[0]:
            row(f"  {rd['outlined'][0]} long files, opened with no limit: the outline", *rd["outlined"][1:])
        for limit in PARTS:
            ta, na, tb, nb = rd[f"part_{limit}"]
            if na:
                row(f"Read of {limit} lines, a call ({na:,} and {nb:,} calls)", ta // na, tb // nb)
        if gr["names"]:
            row(f"Grep for {gr['names']} names, lines that match", *gr["around_0"])
            row("  with two lines around each", *gr["around_2"])
        if df["commits"]:
            row(f"git show of {df['commits']} commits", *df["show"])
            if "read_again" in df:
                row("  reading the changed copies instead", df["show"][0], df["read_again"])
        print(f"  the note at the start of a session: {r['session_note']} tokens;",
              f"files whose copy costs as much or more to read whole: {rd['not_cheaper']};",
              f"searches that cost more: {gr.get('around_0_dearer', 0)} of {gr['names']}")


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("-w", "--work", default=os.path.join(tempfile.gettempdir(), "laconic-calls"))
    ap.add_argument("--bin", metavar="LACONIC", help="measure this build of laconic")
    ap.add_argument("projects", nargs="*", metavar="project", help="any of: " + ", ".join(PROJECTS))
    args = ap.parse_args()
    args.projects = args.projects or list(PROJECTS)
    if unknown := [p for p in args.projects if p not in PROJECTS]:
        ap.error(f"unknown project: {', '.join(unknown)}")
    work = os.path.realpath(args.work)
    setup(work, args.projects, args.bin)
    res = {}
    for name in args.projects:
        print("==", name, flush=True)
        p = Plugin(work, name)
        files = sh(["git", "ls-files", "*.go"], p.src).stdout.split()
        start = p.hook("session-start", "whole")
        r = res[name] = {"commit": PROJECTS[name][1], "session_note": tokens(work, [said("SessionStart", start)])[0]}
        r["read"], ending = reads(work, p, files)
        r["grep"] = searches(work, p, files, ending)
        r["diff"] = diffs(work, p)
        sh("git checkout -q . && git clean -fdxq", p.src)
        with open(f"{work}/calls.json", "w") as f:
            json.dump(res, f, indent=1)
    print()
    report(res)


if __name__ == "__main__":
    main()
