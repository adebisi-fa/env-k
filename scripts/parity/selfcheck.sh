#!/usr/bin/env bash
# envk parity harness — gate self-check (task 1.3).
#
# Proves the replay gate both ways on the local stack:
#   1. committed corpus + TS CLI default entrypoint  -> PASS (exit 0);
#   2. same corpus with ONE added byte in a fixture -> FAIL (exit 1) and the
#      diff names the altered file.
#
# The altered corpus is a throwaway copy; the committed fixtures are never
# modified (checksummed before/after). This is the CI job's failure proof, run
# through the same replay.sh the workflow calls.
#
# usage: selfcheck.sh [FIXTURES_DIR]
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
FIXTURES=${1:-$HERE/fixtures}
[ -d "$FIXTURES" ] || { echo "no fixtures dir: $FIXTURES" >&2; exit 1; }
FIXTURES=$(cd "$FIXTURES" && pwd)

TMP=$(mktemp -d "${TMPDIR:-/tmp}/envk-parity-selfcheck.XXXXXX")
trap 'rm -rf "$TMP"' EXIT
ALTERED="$TMP/altered"
cp -a "$FIXTURES" "$ALTERED"

fixtures_checksum() {
  find "$1" -type f -exec sha256sum {} + | sort -k2 | sha256sum
}
before=$(fixtures_checksum "$FIXTURES")

echo "== 1/2 pristine corpus + TS CLI (expect PASS)"
set +e
"$HERE/replay.sh" "$FIXTURES" >"$TMP/pristine.log" 2>&1
pristine_rc=$?
set -e
grep -E 'REPLAY (OK|FAIL)|cli entrypoint:' "$TMP/pristine.log" || true
echo "replay exit=$pristine_rc (expected 0)"
if [ "$pristine_rc" -ne 0 ]; then
  echo "SELFCHECK FAIL: pristine corpus did not replay (see log)"
  cat "$TMP/pristine.log"
  exit 1
fi

TARGET="$ALTERED/accounts/list-json/stdout.txt"
[ -f "$TARGET" ] || { echo "SELFCHECK FAIL: missing $TARGET" >&2; exit 1; }
size_before=$(wc -c <"$TARGET")
printf 'X' >>"$TARGET"
size_after=$(wc -c <"$TARGET")
[ "$size_after" -eq $((size_before + 1)) ] || {
  echo "SELFCHECK FAIL: alteration was not exactly one byte" >&2
  exit 1
}

echo
echo "== 2/2 one-byte altered fixture (expect FAIL)"
echo "altered $TARGET ($size_before -> $size_after bytes)"
set +e
"$HERE/replay.sh" "$ALTERED" >"$TMP/altered.log" 2>&1
altered_rc=$?
set -e
grep -E 'REPLAY (OK|FAIL)|cli entrypoint:' "$TMP/altered.log" || true
echo "replay exit=$altered_rc (expected 1)"
if [ "$altered_rc" -eq 0 ]; then
  echo "SELFCHECK FAIL: altered fixture replayed cleanly (gate did not catch it)"
  cat "$TMP/altered.log"
  exit 1
fi
if ! grep -q 'REPLAY FAIL' "$TMP/altered.log"; then
  echo "SELFCHECK FAIL: replay did not reach the diff (infrastructure failure?)"
  cat "$TMP/altered.log"
  exit 1
fi
if ! grep -q 'accounts/list-json/stdout.txt' "$TMP/altered.log"; then
  echo "SELFCHECK FAIL: diff does not name the altered fixture"
  cat "$TMP/altered.log"
  exit 1
fi

echo "diff excerpt:"
grep -A4 -m1 '^diff -r .*accounts/list-json/stdout.txt' "$TMP/altered.log" || true

after=$(fixtures_checksum "$FIXTURES")
if [ "$before" != "$after" ]; then
  echo "SELFCHECK FAIL: committed fixtures changed during self-check" >&2
  exit 1
fi

echo
echo "SELFCHECK OK: TS CLI passes the committed corpus (exit 0); one-byte altered fixture fails (exit $altered_rc); committed fixtures untouched"
