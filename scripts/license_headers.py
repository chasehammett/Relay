#!/usr/bin/env python3
# Copyright 2026 Chase Hammett
# SPDX-License-Identifier: Apache-2.0
"""Put relay's copyright and license line at the top of every source file.

    python3 scripts/license_headers.py          # add the header where it is missing
    python3 scripts/license_headers.py -check   # fail if any file lacks it (CI)

Left alone: test fixtures (examples/*/testdata), generated Wails bindings,
fonts, and third-party code, which keep their own notices.
"""
import os
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OWNER = "Copyright 2026 Chase Hammett"
SPDX = "SPDX-License-Identifier: Apache-2.0"
STYLE = {  # extension -> (line prefix, block open, block close)
    ".go": ("// ", None, None), ".js": ("// ", None, None), ".mjs": ("// ", None, None), ".cjs": ("// ", None, None),
    ".css": (None, "/* ", " */"), ".html": (None, "<!-- ", " -->"),
    ".sh": ("# ", None, None), ".py": ("# ", None, None),
}
SKIP = ("/testdata/", "desktop/frontend/wailsjs/", "/node_modules/")


def files():
    out = subprocess.run(["git", "ls-files"], cwd=ROOT, check=True, capture_output=True, text=True).stdout.split()
    return [f for f in out if os.path.splitext(f)[1] in STYLE and not any(s in "/" + f for s in SKIP)]


def header(ext):
    prefix, open_, close = STYLE[ext]
    if prefix:
        return f"{prefix}{OWNER}\n{prefix}{SPDX}\n"
    return f"{open_}{OWNER}. {SPDX}{close}\n"


def add(text, ext):
    """text with the header added after any line that must stay first."""
    lines = text.splitlines(keepends=True)
    keep = 0
    if lines and lines[0].startswith("#!"):  # a shebang stays on line one
        keep = 1
    if ext == ".html" and lines and lines[0].lower().startswith("<!doctype"):
        keep = 1
    head = header(ext)
    # Go: a blank line keeps the header out of the package's doc comment.
    sep = "\n" if ext == ".go" or (keep == 0 and STYLE[ext][0]) else ""
    return "".join(lines[:keep]) + head + sep + "".join(lines[keep:])


def main():
    check = "-check" in sys.argv
    missing = []
    for f in files():
        p = os.path.join(ROOT, f)
        text = open(p, encoding="utf-8").read()
        if SPDX in text[:400]:
            continue
        missing.append(f)
        if not check:
            with open(p, "w", encoding="utf-8") as w:
                w.write(add(text, os.path.splitext(f)[1]))
    if check and missing:
        sys.exit("files without the license header (run python3 scripts/license_headers.py):\n  " + "\n  ".join(missing))
    print(f"{'checked' if check else 'headed'}: {len(missing) if not check else 0} changed, {len(files())} source files")


if __name__ == "__main__":
    main()
