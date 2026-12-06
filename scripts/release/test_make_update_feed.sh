#!/usr/bin/env bash
# Fixture test for make_update_feed.sh's updater-artifact mapping (task 7.3
# review). No network, no real key: generates a throwaway tauri signer key in
# a temp dir and signs zero-byte stand-ins named exactly as tauri-cli 2.13
# emits them. Asserts:
#   1. mixed bundle tree -> feed carries EXACTLY linux-x86_64 (raw .AppImage),
#      darwin-aarch64 (.app.tar.gz), windows-x86_64 (nsis .exe); .dmg/.deb and
#      the bundler's tools/*.AppImage helpers are NOT signed and NOT in the
#      feed; feed urls are BASE_URL/<basename>.
#   2. empty tree -> exit 1 (an empty feed would silently mean "no update").
# Run: scripts/release/test_make_update_feed.sh
set -euo pipefail

REPO_ROOT=$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)
FEED="$REPO_ROOT/scripts/release/make_update_feed.sh"
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
cd "$REPO_ROOT"   # npx must resolve the repo's @tauri-apps/cli

# Throwaway key (empty password), never leaves $WORK. `tauri signer generate`
# writes the key file ALREADY base64-encoded (single line); make_update_feed.sh
# expects a plaintext .sec like the fork key (it base64s it itself), so decode.
npx tauri signer generate -w "$WORK/test.key" -p "" --ci -f >/dev/null 2>&1 \
  || fail "could not generate throwaway signer key"
[ -f "$WORK/test.key" ] || fail "signer key file not written"
openssl base64 -d -A -in "$WORK/test.key" > "$WORK/test.sec" \
  || fail "generated key did not decode as base64"
head -c 18 "$WORK/test.sec" | grep -q '^untrusted comment' \
  || fail "decoded key is not plaintext minisign format"
KEY="$WORK/test.sec"

B="$WORK/bundle"
mkdir -p "$B"/{appimage,macos,deb,nsis} "$B/appimage/tools"
touch "$B/appimage/envk_3.0.1_amd64.AppImage" \
      "$B/macos/envk_3.0.1_aarch64.app.tar.gz" \
      "$B/macos/envk_3.0.1_aarch64.dmg" \
      "$B/deb/envk_3.0.1_amd64.deb" \
      "$B/nsis/envk_3.0.1_x64-setup.exe" \
      "$B/appimage/tools/linuxdeploy-plugin-appimage-x86_64.AppImage"

"$FEED" --version 3.0.1 --bundles-dir "$B" \
        --base-url https://example.invalid/desktop --key "$KEY" 2>"$WORK/err" \
  || { cat "$WORK/err" >&2; fail "make_update_feed.sh failed on the mixed tree"; }
grep -q 'not an updater artifact, skipping: envk_3.0.1_amd64.deb' "$WORK/err" \
  || fail "deb was not skipped with a warning"
grep -q 'not an updater artifact, skipping: envk_3.0.1_aarch64.dmg' "$WORK/err" \
  || fail "dmg was not skipped with a warning"

keys=$(jq -r '.platforms | keys | join(" ")' "$B/latest.json")
[ "$keys" = "darwin-aarch64 linux-x86_64 windows-x86_64" ] \
  || fail "platform keys are [$keys], expected [darwin-aarch64 linux-x86_64 windows-x86_64]"
[ "$(jq -r '.version' "$B/latest.json")" = "3.0.1" ] || fail "feed version wrong"
jq -e '.platforms | to_entries | map(.value.url)
      | any(test("\\.dmg|\\.deb|tools")) | not' "$B/latest.json" >/dev/null \
  || fail "feed contains a download-only or tools url"
[ "$(jq -r '.platforms["linux-x86_64"].url' "$B/latest.json")" \
    = "https://example.invalid/desktop/envk_3.0.1_amd64.AppImage" ] \
  || fail "linux url is not BASE_URL/<basename> of the raw AppImage"
# the tools/ helper must not even be signed (maxdepth 2 exclusion)
[ ! -f "$B/appimage/tools/linuxdeploy-plugin-appimage-x86_64.AppImage.sig" ] \
  || fail "bundler tools/ helper was signed into the feed"
for f in "$B/appimage/envk_3.0.1_amd64.AppImage" \
         "$B/macos/envk_3.0.1_aarch64.app.tar.gz" \
         "$B/nsis/envk_3.0.1_x64-setup.exe"; do
  [ -s "$f.sig" ] || fail "no .sig produced for $(basename "$f")"
done

mkdir "$WORK/empty"
if "$FEED" --version 1.0.0 --bundles-dir "$WORK/empty" \
     --base-url https://example.invalid/desktop --key "$KEY" 2>/dev/null; then
  fail "empty bundles-dir must exit non-zero (empty feed = silent no-update)"
fi

echo "PASS: mapping fixture (3 platform keys, dmg/deb/tools excluded, empty-dir exit 1)"
