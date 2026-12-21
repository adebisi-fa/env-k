#!/usr/bin/env bash
# Stamp the desktop version from the release tag (or a workflow_dispatch input).
# Tauri reads the version from tauri.conf.json, so the tag is the source of
# truth and no committed bump is required.
set -euo pipefail

v="${1:?usage: stamp_desktop_version.sh X.Y.Z}"
case "$v" in
  *[!0-9A-Za-z.+-]* | "" | .* | *. | *..*)
    echo "invalid desktop version: $v" >&2
    exit 2
    ;;
esac

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$root"

python3 - "$v" <<'PY'
import json
import re
import sys
from pathlib import Path

version = sys.argv[1]

conf = Path("src-tauri/tauri.conf.json")
text = conf.read_text()
new_text, count = re.subn(r'("version"\s*:\s*")[^"]*(")', rf'\g<1>{version}\g<2>', text, count=1)
if count != 1:
    raise SystemExit("tauri.conf.json: version field not found")
json.loads(new_text)  # fail before writing invalid JSON
conf.write_text(new_text)

toml = Path("src-tauri/Cargo.toml")
text = toml.read_text()
new_text, count = re.subn(r'(?m)^version = "[^"]*"$', f'version = "{version}"', text, count=1)
if count != 1:
    raise SystemExit("Cargo.toml: package version not found")
toml.write_text(new_text)

lock = Path("src-tauri/Cargo.lock")
text = lock.read_text()
pattern = r'(?ms)(\[\[package\]\]\nname = "envk"\nversion = )"[^"]*"'
new_text, count = re.subn(pattern, rf'\g<1>"{version}"', text, count=1)
if count != 1:
    raise SystemExit('Cargo.lock: [[package]] name = "envk" version not found')
lock.write_text(new_text)
PY

echo "stamped desktop version $v"
