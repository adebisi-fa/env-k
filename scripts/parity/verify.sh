#!/usr/bin/env bash
# envk parity harness — acceptance checks:
#  - two capture runs against fresh equivalent API state -> byte-identical
#  - the captured corpus replays byte-identically from spec.json in the
#    documented order (the contract 1.3's CI enforces for the Go binary)
#  - real user state (~/.envkey, ~/.config/envkey) untouched (checksums only,
#    contents never printed)
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

state_checksum() {
  { find "$HOME/.envkey" -type f -exec sha256sum {} + 2>/dev/null | sort -k2;
    find "$HOME/.config/envkey" -type f -exec sha256sum {} + 2>/dev/null | sort -k2;
  } | sha256sum
}
before=$(state_checksum)

R1=/tmp/envk-parity-run1
R2=/tmp/envk-parity-run2
rm -rf "$R1" "$R2"
mkdir -p "$R1" "$R2"
"$HERE/capture.sh" "$R1"
"$HERE/capture.sh" "$R2"

if diff -r "$R1" "$R2"; then
  echo "DETERMINISM OK: two capture runs byte-identical"
else
  echo "DETERMINISM FAIL: diff above"
  exit 1
fi

"$HERE/replay.sh" "$R1"

after=$(state_checksum)

if [ "$before" = "$after" ]; then
  echo "STATE ISOLATION OK: real ~/.envkey + ~/.config/envkey checksum unchanged before/after"
else
  echo "STATE ISOLATION FAIL: real user state changed"
  exit 1
fi
