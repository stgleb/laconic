#!/bin/bash
# gotree.sh mirrors Go's own source tree with laconic, puts the mirror copy
# of every Go file under src/ in place of the file, and builds Go from that.
#
#   bench/gotree.sh [-w dir] [--test] [--cross] [--tokens]
#
# The tree is that of the go on PATH, which must be a distribution with its
# src/. Everything is written under dir, by default laconic-gotree in the
# system temp folder; it takes about 3 GB.
#
#   --test   run the tests of the standard library and the commands on the
#            mirror tree, then the packages that fail on the untouched tree
#   --cross  build the standard library from the mirror tree for every
#            platform Go supports
#   --tokens count the tokens of the files and of their copies with
#            gotree.mjs; needs node and npm
set -euo pipefail

usage() {
	echo "usage: gotree.sh [-w dir] [--test] [--cross] [--tokens]" >&2
	exit 2
}

here=$(cd "$(dirname "$0")" && pwd)
work=${TMPDIR:-/tmp}/laconic-gotree
tests=
cross=
count=
while [ $# -gt 0 ]; do
	case $1 in
	-w)
		[ $# -ge 2 ] || usage
		work=$2
		shift 2
		;;
	--test)
		tests=1
		shift
		;;
	--cross)
		cross=1
		shift
		;;
	--tokens)
		count=1
		shift
		;;
	*) usage ;;
	esac
done

from=$(go env GOROOT)
if [ ! -x "$from/src/make.bash" ]; then
	echo "gotree: $from has no src/make.bash" >&2
	exit 1
fi
mkdir -p "$work"
work=$(cd "$work" && pwd)
tree=$work/tree
min=$work/min
log=$work/log
(cd "$here/.." && go build -o "$work/laconic" ./cmd/laconic)

# From here on each tree is built and run with its own tools.
unset GOROOT GOFLAGS
export GOROOT_BOOTSTRAP=$from GOTOOLCHAIN=local GOCACHE=$work/cache-min

# step <name> <dir> <command...> runs the command in dir, with its output in
# a log named after the step, and stops the script if it fails.
step() {
	local name=$1 dir=$2 start=$SECONDS
	shift 2
	if (cd "$dir" && "$@") >"$log/$name.log" 2>&1; then
		echo "$name: ok, $((SECONDS - start)) s"
	else
		echo "$name: FAILED, see $log/$name.log" >&2
		exit 1
	fi
}

rm -rf "$tree" "$min" "$log" "$work/bin"
mkdir -p "$tree" "$min" "$log" "$work/bin"

echo "tree: $from ($(cat "$from/VERSION" | head -1))"
tar -C "$from" --exclude=./bin --exclude=./pkg/tool -cf - . | tar -C "$tree" -xf -
git -C "$tree" init -q
step init "$tree" "$work/laconic" init
tail -2 "$log/init.log"
step verify "$tree" "$work/laconic" verify
tail -1 "$log/verify.log"

# The mirror tree: the same files, with the copy in place of each Go file
# under src/. Files under testdata are input to tests, not source.
tar -C "$tree" --exclude=./.git --exclude=./.laconic --exclude=./laconic.json -cf - . | tar -C "$min" -xf -
n=0
while IFS= read -r -d '' f; do
	case $f in */testdata/*) continue ;; esac
	if [ -f "$tree/.laconic/mirror/$f" ]; then
		cp "$tree/.laconic/mirror/$f" "$min/$f"
		n=$((n + 1))
	fi
done < <(cd "$tree" && find src -name '*.go' -print0)

# A Go file that a program embeds is data of that program, and keeps its text.
grep -rl --include='*.go' '^//go:embed ' "$tree/src" | while read -r f; do
	d=$(dirname "$f")
	sed -n 's|^//go:embed ||p' "$f" | tr ' ' '\n' | while read -r g; do
		case $g in
		*.go) if [ -f "$d/$g" ]; then echo "${d#"$tree"/}/$g"; fi ;;
		esac
	done
done | sort -u >"$work/embedded.txt"
while read -r f; do
	cp "$tree/$f" "$min/$f"
done <"$work/embedded.txt"
echo "mirror tree: $n files replaced by their copies, $(wc -l <"$work/embedded.txt") embedded files put back"

go=$min/bin/go
step make.bash "$min/src" ./make.bash
step commands "$min/src" "$go" build -o "$work/bin/" cmd/...
echo "commands built: $(ls "$work/bin" | wc -l)"
step build "$min/src" "$go" build std cmd
step vet "$min/src" "$go" vet std cmd

if [ -n "$tests" ]; then
	start=$SECONDS
	(cd "$min/src" && "$go" test -short std cmd) >"$log/test-min.log" 2>&1 || true
	failed=$(grep '^FAIL	' "$log/test-min.log" | cut -f2 | tr '\n' ' ')
	echo "tests on the mirror tree: $(grep -c '^ok' "$log/test-min.log" || true) packages pass, $(echo $failed | wc -w) fail, $((SECONDS - start)) s"
	if [ -n "$failed" ]; then
		echo "failing: $failed"
		export GOCACHE=$work/cache-tree
		step make.bash-untouched "$tree/src" ./make.bash
		(cd "$tree/src" && "$tree/bin/go" test -short $failed) >"$log/test-tree.log" 2>&1 || true
		echo "the same packages on the untouched tree: $(grep -c '^ok' "$log/test-tree.log" || true) pass, $(grep -c '^FAIL	' "$log/test-tree.log" || true) fail"
		export GOCACHE=$work/cache-min
	fi
fi

if [ -n "$cross" ]; then
	start=$SECONDS
	n=0
	bad=
	for p in $("$go" tool dist list); do
		if (cd "$min/src" && GOOS=${p%/*} GOARCH=${p#*/} "$go" build std) >"$log/cross-${p%/*}-${p#*/}.log" 2>&1; then
			n=$((n + 1))
		else
			bad="$bad $p"
		fi
	done
	echo "standard library built for $n platforms, $((SECONDS - start)) s${bad:+; FAILED:$bad}"
fi

if [ -n "$count" ]; then
	mkdir -p "$work/tok"
	cp "$here/gotree.mjs" "$here/package.json" "$work/tok/"
	(cd "$work/tok" && npm install --silent && node gotree.mjs "$tree")
fi
