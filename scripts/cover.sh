#!/bin/sh
# Copyright 2026 Chase Hammett
# SPDX-License-Identifier: Apache-2.0
#
# Statement coverage of relay itself, measured the way the code is really
# exercised: every package's tests count toward every package
# (-coverpkg), and the CLI tests that build and run the relay binary run an
# instrumented one whose coverage is merged in. The examples are demos, not
# relay, and are left out.
#
# Usage: scripts/cover.sh [min-percent]   (from the repository root)
#   writes coverage/all.out; `go tool cover -html=coverage/all.out` shows it
set -eu
min=${1:-0}
out=coverage
rm -rf "$out"
mkdir -p "$out/bin"
pkgs=$(go list ./... | grep -v /examples/ | paste -sd, -)
RELAY_COVERDIR="$PWD/$out/bin" go test -count=1 -covermode=atomic -coverpkg="$pkgs" -coverprofile="$out/unit.out" $(go list ./... | grep -v /examples/) > "$out/test.log" 2>&1 || {
	tail -40 "$out/test.log"
	exit 1
}
go tool covdata textfmt -i="$out/bin" -o "$out/bin.out"
python3 scripts/covmerge.py --min "$min" "$out/unit.out" "$out/bin.out" > "$out/all.out"
