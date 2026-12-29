#!/bin/sh
# Copyright 2026 Chase Hammett
# SPDX-License-Identifier: Apache-2.0
#
# Builds the calc benchmark repository: a small Go package with three real
# bugs, each fixed in its own commit with a hidden test. Every hidden test
# checks several values, so a fix that hardcodes the one value a test uses
# does not pass (relay qualify probes exactly that with known_bad patches).
#
# Commit dates and authors are fixed, so the commits, and the task ids
# relay mine derives from them, are the same on every machine.
#
# Usage: examples/benchmarks/calc/build.sh <dir>   (dir must not exist)
set -eu
dir=${1:?usage: build.sh <dir>}
[ ! -e "$dir" ] || { echo "$dir exists" >&2; exit 1; }
mkdir -p "$dir"
cd "$dir"
export GIT_AUTHOR_NAME=Maintainer GIT_AUTHOR_EMAIL=m@example.com GIT_COMMITTER_NAME=Maintainer GIT_COMMITTER_EMAIL=m@example.com
n=0
commit() {
	n=$((n + 1))
	GIT_AUTHOR_DATE="2026-11-0${n}T12:00:00Z" GIT_COMMITTER_DATE="2026-11-0${n}T12:00:00Z" \
		git -c commit.gpgsign=false commit -q -m "$1"
}
git init -q -b main
printf 'module relay.local/calc\n\ngo 1.21\n' > go.mod

cat > clamp.go <<'GO'
package calc

// Clamp limits v to the inclusive range [lower, upper].
func Clamp(v, lower, upper int) int {
	if v < lower {
		return lower
	}
	if v > upper {
		return lower
	}
	return v
}
GO
cat > rangeinc.go <<'GO'
package calc

// InRange reports whether v lies in the inclusive range [lo, hi].
func InRange(v, lo, hi int) bool {
	return lo < v && v <= hi
}
GO
cat > roundup.go <<'GO'
package calc

// RoundUp rounds n up to the next multiple of m (m > 0). A value that is
// already a multiple of m is returned unchanged.
func RoundUp(n, m int) int {
	return (n/m + 1) * m
}
GO
cat > calc_test.go <<'GO'
package calc

import "testing"

func TestClampBelowLowerBound(t *testing.T) {
	for _, c := range [][4]int{{-5, 0, 10, 0}, {-100, -20, 5, -20}, {3, 7, 9, 7}} {
		if got := Clamp(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("Clamp(%d, %d, %d) = %d, want %d", c[0], c[1], c[2], got, c[3])
		}
	}
}

func TestClampInside(t *testing.T) {
	for _, c := range [][4]int{{5, 0, 10, 5}, {-3, -5, 5, -3}, {8, 8, 8, 8}} {
		if got := Clamp(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("Clamp(%d, %d, %d) = %d, want %d", c[0], c[1], c[2], got, c[3])
		}
	}
}

func TestInRangeInterior(t *testing.T) {
	if !InRange(5, 1, 9) || !InRange(0, -3, 3) {
		t.Error("an interior value is in the range")
	}
	if InRange(10, 1, 9) || InRange(-4, -3, 3) || InRange(100, 1, 9) {
		t.Error("a value outside the range is not in it")
	}
}

func TestRoundUpUnaligned(t *testing.T) {
	for _, c := range [][3]int{{5, 4, 8}, {1, 3, 3}, {11, 5, 15}, {99, 10, 100}} {
		if got := RoundUp(c[0], c[1]); got != c[2] {
			t.Errorf("RoundUp(%d, %d) = %d, want %d", c[0], c[1], got, c[2])
		}
	}
}
GO
git add -A
commit "initial calc package"

python3 - <<'PY'
s = open("clamp.go").read()
s = s.replace("\tif v > upper {\n\t\treturn lower", "\tif v > upper {\n\t\treturn upper")
open("clamp.go", "w").write(s)
PY
cat >> calc_test.go <<'GO'

func TestClampAboveUpperBound(t *testing.T) {
	for _, c := range [][4]int{{99, 0, 10, 10}, {11, -5, 7, 7}, {1000, 100, 500, 500}, {1, -1, 0, 0}} {
		if got := Clamp(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("Clamp(%d, %d, %d) = %d, want %d", c[0], c[1], c[2], got, c[3])
		}
	}
}
GO
git add -A
commit "fix: Clamp returns the lower bound for values above the upper bound"

python3 - <<'PY'
s = open("rangeinc.go").read()
s = s.replace("return lo < v && v <= hi", "return lo <= v && v <= hi")
open("rangeinc.go", "w").write(s)
PY
cat >> calc_test.go <<'GO'

func TestInRangeEndpoints(t *testing.T) {
	for _, c := range [][3]int{{5, 5, 5}, {1, 1, 9}, {9, 1, 9}, {-3, -3, 0}, {0, -3, 0}} {
		if !InRange(c[0], c[1], c[2]) {
			t.Errorf("InRange(%d, %d, %d) = false: the range is inclusive", c[0], c[1], c[2])
		}
	}
	if InRange(0, 1, 9) || InRange(-4, -3, 0) {
		t.Error("a value just outside an endpoint is not in the range")
	}
}
GO
git add -A
commit "fix: InRange excludes the lower endpoint"

python3 - <<'PY'
s = open("roundup.go").read()
s = s.replace("return (n/m + 1) * m", "return (n + m - 1) / m * m")
open("roundup.go", "w").write(s)
PY
cat >> calc_test.go <<'GO'

func TestRoundUpAligned(t *testing.T) {
	for _, c := range [][3]int{{8, 4, 8}, {12, 3, 12}, {0, 5, 0}, {100, 10, 100}, {7, 7, 7}} {
		if got := RoundUp(c[0], c[1]); got != c[2] {
			t.Errorf("RoundUp(%d, %d) = %d, want %d", c[0], c[1], got, c[2])
		}
	}
}
GO
git add -A
commit "fix: RoundUp moves values that are already aligned"
git log --oneline
