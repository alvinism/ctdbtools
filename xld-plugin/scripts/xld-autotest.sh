#!/bin/sh
# Runs the built plugin inside a throwaway copy of XLD and prints the report.
#
# The copy gets its own bundle identifier and home folder, so it does not read
# or write your real XLD preferences or plugin folder. (Running the real
# XLD.app binary would: macOS keys preferences on the bundle identifier, not on
# the home folder.) The copy starts with XLD's factory settings.
#
#   scripts/xld-autotest.sh <cue-or-folder>          verify a path directly
#   scripts/xld-autotest.sh --open <cue-file>        open it in XLD, then use
#                                                    the "Verify with CTDB" path
# --open only takes a CUE file: XLD starts converting any other audio file the
# moment it is opened, writing output next to the source.
# Environment:
#   PNG=<file>      also save a picture of the result window
#   CANCEL=<secs>   press Cancel that long after starting
#   DIALOG_PNG=<file>  save a picture of the repair dialog and stop
#   REPAIR=<dir>    repair into that folder instead of verifying
#   FORMAT=<name>   XLD output format for the repair, as named in XLD's
#                   preferences (default "FLAC")
#   ARCH=x86_64     run XLD (and so the plugin) under Rosetta
set -eu

here=$(cd "$(dirname "$0")/.." && pwd)
app=${XLD_APP:-/Applications/XLD.app}
testid=jp.tmkk.XLD.ctdbautotest
bundle=${BUNDLE:-$here/build/XLDCTDBPlugin.bundle}
[ -d "$bundle" ] || { echo "build the plugin first: make" >&2; exit 1; }

mode=path
if [ "${1:-}" = "--open" ]; then mode=open; shift; fi
[ $# -eq 1 ] || { echo "usage: $0 [--open] <path>" >&2; exit 2; }
target=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
if [ "$mode" = open ]; then
	case "$target" in
		*.cue|*.CUE) ;;
		*) echo "--open only accepts a .cue file" >&2; exit 2 ;;
	esac
fi

tmp=$(mktemp -d)
cleanup() {
	rm -rf "$tmp"
	env -u CFFIXED_USER_HOME defaults delete "$testid" >/dev/null 2>&1 || true
	rm -f "$HOME/Library/Preferences/$testid.plist"
}
trap cleanup EXIT
cp -Rc "$app" "$tmp/XLD.app" 2>/dev/null || cp -R "$app" "$tmp/XLD.app"
plutil -replace CFBundleIdentifier -string "$testid" "$tmp/XLD.app/Contents/Info.plist"
xld="$tmp/XLD.app/Contents/MacOS/XLD"
mkdir -p "$tmp/home/Library/Application Support/XLD/PlugIns"
cp -R "$bundle" "$tmp/home/Library/Application Support/XLD/PlugIns/"

export CFFIXED_USER_HOME="$tmp/home"
export XLDCTDB_AUTOTEST_OUT="$tmp/report.txt"
[ -z "${PNG:-}" ] || export XLDCTDB_AUTOTEST_PNG="$PNG"
[ -z "${CANCEL:-}" ] || export XLDCTDB_AUTOTEST_CANCEL="$CANCEL"
[ -z "${DIALOG_PNG:-}" ] || export XLDCTDB_AUTOTEST_DIALOG_PNG="$DIALOG_PNG"
format=
if [ -n "${REPAIR:-}" ]; then
	export XLDCTDB_AUTOTEST_REPAIR="$REPAIR"
	format="${FORMAT:-FLAC}"
fi
run=
[ -z "${ARCH:-}" ] || run="arch -$ARCH"
# "-Key value" arguments are read as preferences for this launch only.
if [ "$mode" = open ]; then
	XLDCTDB_AUTOTEST=@open $run "$xld" "$target" >"$tmp/xld.log" 2>&1 &
elif [ -n "$format" ]; then
	XLDCTDB_AUTOTEST="$target" $run "$xld" -OutputFormatName "$format" >"$tmp/xld.log" 2>&1 &
else
	XLDCTDB_AUTOTEST="$target" $run "$xld" >"$tmp/xld.log" 2>&1 &
fi
pid=$!

i=0
while [ ! -f "$tmp/report.txt" ] && kill -0 "$pid" 2>/dev/null && [ $i -lt ${TIMEOUT:-600} ]; do
	sleep 1
	i=$((i + 1))
done
kill "$pid" 2>/dev/null || true
wait "$pid" 2>/dev/null || true   # so its preferences are flushed before the cleanup deletes them
sleep 1
if [ ! -f "$tmp/report.txt" ]; then
	echo "no report produced; XLD log:" >&2
	cat "$tmp/xld.log" >&2
	exit 1
fi
cat "$tmp/report.txt"
