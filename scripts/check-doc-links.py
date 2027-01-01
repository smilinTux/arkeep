#!/usr/bin/env python3
"""Fail when a relative link, image or heading anchor in the given Markdown files does not exist."""
import pathlib
import re
import sys


def anchors(path):
    text = re.sub(r"```.*?```", "", path.read_text(encoding="utf-8"), flags=re.S)
    found = set()
    for title in re.findall(r"^#+ +(.+?) *$", text, re.M):
        title = re.sub(r"\[([^]]*)\]\([^)]*\)", r"\1", title).lower()
        found.add(re.sub(r"[^\w\- ]", "", title).replace(" ", "-"))
    return found


bad = []
for arg in sys.argv[1:]:
    root = pathlib.Path(arg)
    for doc in sorted(root.rglob("*.md")) if root.is_dir() else [root]:
        for target in re.findall(r"\]\(([^)\s]+)\)", doc.read_text(encoding="utf-8")):
            if re.match(r"[a-z]+:", target):
                continue
            name, _, anchor = target.partition("#")
            path = doc.parent / name if name else doc
            if not path.exists():
                bad.append(f"{doc}: {target}")
            elif anchor and path.suffix == ".md" and anchor not in anchors(path):
                bad.append(f"{doc}: {target} (no such heading)")
print("\n".join(bad))
sys.exit(bool(bad))
