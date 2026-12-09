#!/usr/bin/env python3
"""Semantic diff: TS oracle target_snapshot.json vs Go go_snapshot.json.

Both snapshots are produced by the harness in an id-independent shape
(names/labels, not server ids), so a plain structural compare is meaningful.
"""
import json
import sys
from pathlib import Path

STATE = Path(__file__).resolve().parent / ".state" / "org_import"


def load(name):
    with open(STATE / name) as f:
        return json.load(f)


def diff(label, a, b, out):
    if a == b:
        return
    if isinstance(a, dict) and isinstance(b, dict):
        for key in sorted(set(a) | set(b)):
            diff(f"{label}.{key}", a.get(key), b.get(key), out)
        return
    if isinstance(a, list) and isinstance(b, list):
        if len(a) != len(b):
            out.append(f"{label}: length {len(a)} != {len(b)}")
        for i, (x, y) in enumerate(zip(a, b)):
            diff(f"{label}[{i}]", x, y, out)
        return
    out.append(f"{label}: {a!r} != {b!r}")


def main():
    ts = load("target_snapshot.json")
    go = load("go_snapshot.json")
    out = []
    diff("snapshot", ts, go, out)
    if out:
        print(f"DIFF ({len(out)} difference(s)):")
        for line in out[:80]:
            print(" ", line)
        return 1
    print("OK: Go import matches the TS oracle snapshot")
    return 0


if __name__ == "__main__":
    sys.exit(main())
