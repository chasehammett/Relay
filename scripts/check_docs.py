#!/usr/bin/env python3
# Copyright 2026 Chase Hammett
# SPDX-License-Identifier: Apache-2.0
"""Check that the docs only reference code that exists.

Usage: python3 scripts/check_docs.py   (from the repository root)

For README.md and every file under docs/, it verifies:
  - relative markdown links point at files that exist
  - backticked repository paths (internal/..., cmd/..., examples/..., docs/...,
    scripts/...) exist
  - backticked Go file names (`workers.go`) exist somewhere in the repository
  - "`Name` in `file.go`" and "`Name` (`file.go`)" name a func, method, type,
    var or const that is declared in that file
  - every TestXxx name is a real test function
  - every `relay <command>` named in a doc is a real command, and every
    -flag written after it is one that command defines
  - every "key": in a JSON example is a field relay reads (config or case file)

Exits non-zero and lists every broken reference, so a doc can't silently
drift away from the code it explains.
"""
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
CONTEXTS = sorted(p for p in ROOT.rglob("CONTEXT.md") if not {".git", "node_modules", ".relay"} & set(p.parts))
DOCS = [ROOT / "README.md", ROOT / "CHANGELOG.md", ROOT / "SECURITY.md", ROOT / "AGENTS.md", ROOT / "CONTRIBUTING.md",
        *sorted((ROOT / "docs").rglob("*.md")), *[c for c in CONTEXTS if (ROOT / "docs") not in c.parents]]

go_files = [p for p in ROOT.rglob("*.go") if ".git" not in p.parts]
by_name = {}
for p in go_files:
    by_name.setdefault(p.name, []).append(p)

def declared(path: pathlib.Path, name: str) -> bool:
    src = path.read_text()
    pats = [
        rf"^func {name}\b",                      # func Name / func Name[T]
        rf"^func \([^)]*\) {name}\(",            # method
        rf"^type {name}\b",
        rf"^(var|const) {name}\b",
        rf"^\t{name}\b.*=",                      # inside a var/const block
        rf"^\t{name}\s+[A-Za-z]",                # const block entry with a type
    ]
    return any(re.search(p, src, re.M) for p in pats)

all_tests = set()
for p in go_files:
    if p.name.endswith("_test.go"):
        all_tests.update(re.findall(r"^func (Test\w+)\(", p.read_text(), re.M))

PATH_PREFIXES = ("internal/", "cmd/", "examples/", "docs/", "scripts/")
errors = []
checked = {"links": 0, "paths": 0, "files": 0, "symbols": 0, "tests": 0, "commands": 0, "flags": 0, "keys": 0, "contracts": 0}

# Commands and their flags, read from cmd/relay: main.go maps a command to
# its func, and the file declaring that func defines the command's flags.
CMD = ROOT / "cmd" / "relay"
main_src = (CMD / "main.go").read_text()
commands = {}
for name, fn in re.findall(r'^\t"([a-z-]+)":\s+(?:func\([^)]*\)[^{]*\{\s*return\s+)?(cmd\w+)', main_src, re.M):
    commands[name] = fn
commands.update({"version": None, "help": None})
flag_re = re.compile(r'fs\.(?:String|Bool|Int|Int64|Float64|Duration|Var|StringVar|BoolVar|IntVar|Float64Var|DurationVar|Func)\((?:&[\w.]+,\s*)?"([\w-]+)"')
files_flags = {}
for f in CMD.glob("*.go"):
    if not f.name.endswith("_test.go"):
        files_flags[f.name] = set(flag_re.findall(f.read_text()))
def flags_of(fn):
    for f in CMD.glob("*.go"):
        if not f.name.endswith("_test.go") and re.search(rf"^func {fn}\(", f.read_text(), re.M):
            return files_flags[f.name]
    return set()
cmd_flags = {c: (flags_of(fn) if fn else set()) | {"h", "help"} for c, fn in commands.items()}

# Fields relay's config reads: every json tag in internal/config.
config_keys = set()
for f in (ROOT / "internal" / "config").glob("*.go"):
    config_keys.update(re.findall(r'json:"([a-z_0-9]+)', f.read_text()))
# Other files relay reads that docs show as JSON: case files (relay qualify).
config_keys.update(re.findall(r'json:"([a-z_0-9]+)', (ROOT / "internal" / "eval" / "case.go").read_text()))

def check_command_line(rel, line):
    m = re.search(r"\brelay ([a-z][a-z-]*)\b(.*)", line)
    if not m:
        return
    name, rest = m.group(1), m.group(2).split("#")[0]
    rest = re.sub(r'"[^"]*"|\'[^\']*\'', "", rest)  # a quoted goal is not flags
    if name not in commands:
        return
    checked["commands"] += 1
    for fl in re.findall(r"(?:^|\s)-{1,2}([a-z][\w-]*)", rest):
        checked["flags"] += 1
        if fl not in cmd_flags[name]:
            errors.append(f"{rel}: relay {name} has no flag -{fl}")

for doc in DOCS:
    text = doc.read_text()
    rel = doc.relative_to(ROOT)
    # drop fenced code blocks for name checks; paths in prose matter most
    prose = re.sub(r"```.*?```", "", text, flags=re.S)

    for link in re.findall(r"\]\(([^)#\s]+)(?:#[^)]*)?\)", text):
        if re.match(r"[a-z]+://", link) or link.startswith("mailto:"):
            continue
        checked["links"] += 1
        if not (doc.parent / link).resolve().exists():
            errors.append(f"{rel}: broken link {link}")

    for tok in re.findall(r"`([^`\s]+)`", prose):
        tok = tok.rstrip(".,:;")
        if tok.startswith(PATH_PREFIXES):
            path = tok.split(":")[0]
            if "<" in path or "*" in path:
                continue
            checked["paths"] += 1
            if not (ROOT / path).exists():
                errors.append(f"{rel}: missing path {tok}")
        elif re.fullmatch(r"[a-z0-9_]+\.go", tok):
            checked["files"] += 1
            if tok not in by_name:
                errors.append(f"{rel}: no Go file named {tok}")

    for name, file in re.findall(r"`([A-Za-z_][A-Za-z0-9_]*)`\s*(?:in|\()\s*`([^`]+\.go)`", prose):
        checked["symbols"] += 1
        candidates = [ROOT / file] if "/" in file else by_name.get(file, [])
        candidates = [c for c in candidates if c.exists()]
        if not candidates:
            errors.append(f"{rel}: {name} refers to missing file {file}")
        elif not any(declared(c, name) for c in candidates):
            errors.append(f"{rel}: {name} is not declared in {file}")

    # commands and flags, in code blocks and in inline code
    blocks = re.findall(r"```(?:sh|bash|console|text)?\n(.*?)```", text, flags=re.S)
    for block in blocks:
        for line in block.splitlines():
            if line.lstrip().startswith(("relay ", "$ relay ")):
                check_command_line(rel, line)
    for code in re.findall(r"`(relay [^`]+)`", prose):
        check_command_line(rel, code)
    for name in re.findall(r"`relay ([a-z][a-z-]+)", prose):
        if name not in commands and name not in ("json", "serve's"):
            errors.append(f"{rel}: no command relay {name}")

    # keys in JSON examples
    for block in re.findall(r"```(?:json|jsonc)\n(.*?)```", text, flags=re.S):
        # names the example defines itself (agents are a map of name to
        # settings) and difficulty levels are map keys, not config fields
        names = set(re.findall(r'"([\w.-]+)"\s*:\s*\{', block)) - config_keys
        names |= {"easy", "medium", "hard"}
        for key in re.findall(r'"([a-z_][a-z_0-9]*)"\s*:', block):
            checked["keys"] += 1
            if key not in config_keys and key not in names:
                errors.append(f"{rel}: JSON example uses {key!r}, which relay's config does not read")

    # tests the doc itself defines (exercise solutions) are allowed
    defined_here = set(re.findall(r"func (Test\w+)\(", text))
    for t in set(re.findall(r"\b(Test[A-Z]\w+)\b", text)) - defined_here:
        checked["tests"] += 1
        if t not in all_tests:
            errors.append(f"{rel}: no test named {t}")

# The repository is an ICM workspace: a small entry file that routes, a
# pointer for tools that read another name, and a contract in every working
# folder with the four sections, each routed to from the entry file.
entry = (ROOT / "AGENTS.md").read_text()
if entry.count("\n") > 60:
    errors.append(f"AGENTS.md: {entry.count(chr(10))} lines; the entry file routes and stays under 60")
if (ROOT / "CLAUDE.md").read_text() != "@AGENTS.md\n":
    errors.append("CLAUDE.md: should be the one-line pointer @AGENTS.md")
for c in CONTEXTS:
    rel = c.relative_to(ROOT).as_posix()
    text = c.read_text()
    for head in ("## Inputs", "## Process", "## Outputs", "## Check"):
        if head not in text:
            errors.append(f"{rel}: contract lacks {head}")
    if f"`{rel}`" not in entry:
        errors.append(f"{rel}: AGENTS.md does not route to it")
    checked["contracts"] += 1
for ref in re.findall(r"`([\w./-]+/CONTEXT\.md)`", entry):
    if not (ROOT / ref).exists():
        errors.append(f"AGENTS.md: routes to {ref}, which does not exist")

if errors:
    print("\n".join(sorted(set(errors))))
    sys.exit(f"{len(set(errors))} broken doc reference(s)")
print(f"docs ok: {len(DOCS)} files; " + ", ".join(f"{n} {k}" for k, n in checked.items()) + " verified")
