#!/usr/bin/env bash
# envk parity harness — Go-shape candidate proof (task 1.3 fix round).
#
# Proves the gate is correct for a DIRECT-executable candidate (not node, no
# leading args) whose stderr differs on known-error fixtures:
#   1. dummy direct executable, custom stderr on nonzero exit -> PASS (the
#      four known-error cases carry skipStderr; exit code + stdout enforced);
#   2. the same replay compared with skipStderr stripped -> FAIL on the
#      blocks/list stderr (proves the flag is what makes (1) pass);
#   3. dummy that appends to stdout on error -> FAIL (stdout is still enforced).
#
# The dummy proxies the TS CLI's stdout/exit code so the pass is meaningful;
# only stderr differs — exactly the shape a Go port has.
#
# usage: selfcheck-go-shape.sh [FIXTURES_DIR]
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
FIXTURES=${1:-$HERE/fixtures}
[ -d "$FIXTURES" ] || { echo "no fixtures dir: $FIXTURES" >&2; exit 1; }
FIXTURES=$(cd "$FIXTURES" && pwd)

TMP=$(mktemp -d "${TMPDIR:-/tmp}/envk-parity-go-shape.XXXXXX")
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$TMP/candidates/good" "$TMP/candidates/badstdout"

cat >"$TMP/candidates/good/envk" <<'EOF'
#!/usr/bin/env bash
# Go-shape dummy: direct executable (argv[0] = /candidate/envk). Proxies the
# TS CLI stdout/exit code, but emits implementation-specific stderr on failure.
out=$(mktemp)
err=$(mktemp)
trap 'rm -f "$out" "$err"' EXIT
node /cli/envkey-cli.js "$@" >"$out" 2>"$err"
rc=$?
cat "$out"
if [ "$rc" -ne 0 ]; then
  printf 'envk: command failed (implementation-specific stderr)\n' >&2
else
  cat "$err" >&2
fi
exit "$rc"
EOF

cat >"$TMP/candidates/badstdout/envk" <<'EOF'
#!/usr/bin/env bash
# Same as the good dummy, but tampers with stdout on failure to prove the gate
# still enforces stdout for skipStderr cases.
out=$(mktemp)
err=$(mktemp)
trap 'rm -f "$out" "$err"' EXIT
node /cli/envkey-cli.js "$@" >"$out" 2>"$err"
rc=$?
if [ "$rc" -ne 0 ]; then
  printf 'TAMPERED STDOUT\n' >>"$out"
  printf 'envk: command failed (implementation-specific stderr)\n' >&2
else
  cat "$err" >&2
fi
cat "$out"
exit "$rc"
EOF

chmod +x "$TMP/candidates/good/envk" "$TMP/candidates/badstdout/envk"

strip_skip_stderr() {
  node - "$1" <<'EOF'
const fs = require("fs");
const path = require("path");
const walk = (dir) => {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, entry.name);
    if (entry.isDirectory()) walk(p);
    else if (entry.name === "spec.json") {
      const spec = JSON.parse(fs.readFileSync(p, "utf8"));
      delete spec.skipStderr;
      fs.writeFileSync(p, JSON.stringify(spec, null, 2) + "\n");
    }
  }
};
walk(process.argv[2]);
EOF
}

echo "== 1/3 direct-executable dummy, different stderr on known-error cases (expect PASS)"
set +e
"$HERE/replay.sh" "$FIXTURES" --cli-exec "$TMP/candidates/good/envk" >"$TMP/good.log" 2>&1
good_rc=$?
set -e
grep -E 'cli entrypoint:|REPLAY (OK|FAIL)' "$TMP/good.log" || true
echo "replay exit=$good_rc (expected 0)"
if [ "$good_rc" -ne 0 ]; then
  echo "SELFCHECK FAIL: direct-executable candidate did not pass"
  cat "$TMP/good.log"
  exit 1
fi

REPLAY_OUT=$(sed -n 's/^replay output: //p' "$TMP/good.log" | tail -1)
[ -d "$REPLAY_OUT" ] || { echo "SELFCHECK FAIL: replay output not found" >&2; exit 1; }
echo "known-error stderr emitted by the dummy differs from the fixture:"
diff -u "$FIXTURES/blocks/list/stderr.txt" "$REPLAY_OUT/blocks/list/stderr.txt" | head -8 || true
if cmp -s "$FIXTURES/blocks/list/stdout.txt" "$REPLAY_OUT/blocks/list/stdout.txt"; then
  echo "blocks/list stdout still matches the fixture (stdout enforced)"
else
  echo "SELFCHECK FAIL: blocks/list stdout changed in the passing replay" >&2
  exit 1
fi

echo
echo "== 2/3 same replay compared with skipStderr stripped (expect FAIL)"
cp -a "$FIXTURES" "$TMP/flagless-expected"
cp -a "$REPLAY_OUT" "$TMP/flagless-actual"
strip_skip_stderr "$TMP/flagless-expected"
strip_skip_stderr "$TMP/flagless-actual"
set +e
node "$HERE/compare.js" "$TMP/flagless-expected" "$TMP/flagless-actual" >"$TMP/flagless.log" 2>&1
flagless_rc=$?
set -e
head -8 "$TMP/flagless.log"
echo "compare exit=$flagless_rc (expected 1)"
if [ "$flagless_rc" -ne 1 ] || ! grep -q 'DIFF: blocks/list/stderr.txt' "$TMP/flagless.log"; then
  echo "SELFCHECK FAIL: skipStderr flag is not load-bearing"
  cat "$TMP/flagless.log"
  exit 1
fi

echo
echo "== 3/3 stdout tampering on a known-error case (expect FAIL)"
set +e
"$HERE/replay.sh" "$FIXTURES" --cli-exec "$TMP/candidates/badstdout/envk" >"$TMP/bad.log" 2>&1
bad_rc=$?
set -e
grep -E 'REPLAY (OK|FAIL)' "$TMP/bad.log" || true
echo "replay exit=$bad_rc (expected 1)"
if [ "$bad_rc" -ne 1 ] ||
  ! grep -q 'REPLAY FAIL' "$TMP/bad.log" ||
  ! grep -q 'DIFF: blocks/list/stdout.txt' "$TMP/bad.log"; then
  echo "SELFCHECK FAIL: stdout change on a skipStderr case was not rejected"
  cat "$TMP/bad.log"
  exit 1
fi
grep -A4 -m1 'DIFF: blocks/list/stdout.txt' "$TMP/bad.log" || true

echo
echo "GO-SHAPE SELFCHECK OK: direct-executable candidate with different stderr passes; stripped skipStderr fails on stderr; tampered stdout still fails"
