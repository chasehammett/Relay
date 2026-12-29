#!/usr/bin/env python3
# Copyright 2026 Chase Hammett
# SPDX-License-Identifier: Apache-2.0
"""Merge Go coverage profiles and report statement coverage per package.

Usage: covmerge.py [--min PERCENT] profile... > merged.out

A block counts as covered if any profile ran it. Writes the merged profile
(mode: set) to stdout and the per-package table to stderr, lowest first.
Exits non-zero if the total is under --min.
"""
import collections
import sys

args = sys.argv[1:]
minimum = 0.0
if args[:1] == ["--min"]:
    minimum, args = float(args[1]), args[2:]

blocks = {}
for path in args:
    with open(path) as f:
        for line in f:
            if line.startswith("mode:") or not line.strip():
                continue
            loc, stmts, count = line.rsplit(" ", 2)
            if "/examples/" in loc:
                continue
            prev = blocks.get(loc, (int(stmts), 0))
            blocks[loc] = (int(stmts), max(prev[1], 1 if int(count) > 0 else 0))

print("mode: set")
pkg = collections.defaultdict(lambda: [0, 0])
for loc, (stmts, hit) in sorted(blocks.items()):
    print(f"{loc} {stmts} {hit}")
    name = loc.split(":", 1)[0].rsplit("/", 1)[0]
    pkg[name][0] += stmts
    pkg[name][1] += stmts * hit

total = [sum(v[0] for v in pkg.values()), sum(v[1] for v in pkg.values())]
rows = sorted(pkg.items(), key=lambda kv: kv[1][1] / kv[1][0] if kv[1][0] else 1)
for name, (n, hit) in rows:
    short = name.replace("github.com/chasehammett/relay/", "")
    print(f"{100 * hit / n:6.1f}%  {n - hit:5d} uncovered  {short}", file=sys.stderr)
pct = 100 * total[1] / total[0] if total[0] else 100
print(f"{pct:6.1f}%  {total[0] - total[1]:5d} uncovered  total ({total[0]} statements)", file=sys.stderr)
if pct < minimum:
    sys.exit(f"coverage {pct:.1f}% is under the {minimum}% minimum")
