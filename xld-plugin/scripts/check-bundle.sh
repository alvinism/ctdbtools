#!/bin/sh
# Loads a built XLDCTDBPlugin.bundle outside XLD and checks that the Go core
# inside it starts and reports the expected version, for each architecture
# this Mac can run.
#
#   scripts/check-bundle.sh <bundle> <expected-version>
set -eu

bundle=$1
want=$2
binary="$bundle/Contents/MacOS/XLDCTDBPlugin"

load='
import ctypes, sys
lib = ctypes.CDLL(sys.argv[1])
lib.CTDBToolsVersion.restype = ctypes.c_char_p
print(lib.CTDBToolsVersion().decode())
'

for arch in arm64 x86_64; do
	if ! arch -"$arch" /usr/bin/true 2>/dev/null; then
		echo "$arch: cannot run on this Mac, skipped"
		continue
	fi
	got=$(arch -"$arch" /usr/bin/python3 -c "$load" "$binary")
	if [ "$got" != "$want" ]; then
		echo "$arch: core reports version '$got', expected '$want'" >&2
		exit 1
	fi
	echo "$arch: loads, core version $got"
done
