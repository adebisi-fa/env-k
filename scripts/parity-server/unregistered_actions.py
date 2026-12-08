#!/usr/bin/env python3
"""Verify the community servers 404 the cloud-only action types identically.

Enumerates every action type in the TS enum, asks the TS oracle and the Go
server for each, and requires that every type the TS server answers with the
"No handler matched the API action type" 404 gets the byte-identical answer from
Go. Registered types are ignored (their auth/validation errors are unrelated).

Usage:
  python3 unregistered_actions.py            # live check TS vs Go
  python3 unregistered_actions.py --write    # refresh the fixture from TS
  python3 unregistered_actions.py --fixture-only  # check Go against the fixture

Env: TS_URL (default http://127.0.0.1:3014), GO_URL (default http://127.0.0.1:3111),
ACTION_TYPE_FILE (default the vendored core enum).
"""
import json
import os
import re
import sys
import urllib.request
import urllib.error

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.abspath(os.path.join(HERE, "..", ".."))
TS_URL = os.environ.get("TS_URL", "http://127.0.0.1:3014")
GO_URL = os.environ.get("GO_URL", "http://127.0.0.1:3111")
ENUM = os.environ.get(
    "ACTION_TYPE_FILE",
    os.path.join(REPO, "public/app/core/src/types/api/action_type.ts"),
)
FIXTURE = os.path.join(HERE, "unregistered_actions.fixture.json")
NOT_FOUND = "No handler matched the API action type"


def action_types():
    src = open(ENUM, encoding="utf8").read()
    return sorted(set(re.findall(r'"(envkey/api/[A-Z0-9_]+)"', src)))


def post(base, action_type):
    body = json.dumps(
        {
            "type": action_type,
            "payload": {},
            "meta": {
                "client": {"clientName": "core", "clientVersion": "2.0.24"},
                "auth": {"type": "clientUserAuthParams"},
            },
        }
    ).encode()
    req = urllib.request.Request(
        base + "/action", data=body, method="POST",
        headers={"Content-Type": "application/json"},
    )
    try:
        with urllib.request.urlopen(req, timeout=10) as r:
            return r.status, r.read().decode()
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode()
    except Exception as e:  # noqa: BLE001 - surfaced verbatim to the caller
        return 0, str(e)


def normalize(status, body):
    """Status + the api error fields; TS's development stack is env-specific."""
    if not status:
        return {"status": status, "body": body}
    try:
        payload = json.loads(body)
    except ValueError:
        return {"status": status, "body": body}
    err = payload.get("error") or {}
    return {
        "status": status,
        "body": {
            "type": payload.get("type"),
            "error": {k: err[k] for k in ("name", "message", "code") if k in err},
        },
    }


def is_unregistered(status, body):
    if status != 404:
        return False
    try:
        payload = json.loads(body)
    except ValueError:
        return False
    err = payload.get("error") or {}
    return err.get("message") == NOT_FOUND


def main():
    types = action_types()
    write = "--write" in sys.argv
    fixture_only = "--fixture-only" in sys.argv

    if write:
        fixture = {}
        for t in types:
            status, body = post(TS_URL, t)
            if is_unregistered(status, body):
                fixture[t] = normalize(status, body)
        if not fixture:
            print(f"no unregistered types found via TS oracle at {TS_URL}; refusing to overwrite {FIXTURE}")
            return 1
        with open(FIXTURE, "w", encoding="utf8") as f:
            json.dump(fixture, f, indent=2, sort_keys=True)
            f.write("\n")
        print(f"wrote {len(fixture)} unregistered types to {FIXTURE}")
        return 0

    if fixture_only:
        with open(FIXTURE, encoding="utf8") as f:
            fixture = json.load(f)
        expected = {t: {"status": v["status"], "body": v["body"]} for t, v in fixture.items()}
        label = "fixture"
    else:
        expected = {}
        for t in types:
            status, body = post(TS_URL, t)
            if is_unregistered(status, body):
                expected[t] = normalize(status, body)
        label = "TS oracle"

    if not expected:
        print(f"no unregistered types found via {label}; is it running?")
        return 1

    failures = 0
    for t, want in sorted(expected.items()):
        status, body = post(GO_URL, t)
        got = normalize(status, body)
        if got != want:
            failures += 1
            print(f"MISMATCH {t}\n  want {want}\n  got  {got}")
    print(
        f"{len(expected)} unregistered types compared against {label}: "
        f"{'clean' if failures == 0 else f'{failures} mismatches'}"
    )
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
