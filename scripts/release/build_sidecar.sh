#!/usr/bin/env bash
# Build the Go CLI (public/app/client/cli) as the Tauri `envk-cli`
# externalBin for one target triple (change port-cli-to-go, task 5.2).
#
# Usage: scripts/release/build_sidecar.sh [target-triple]
#   Default target: host triple reported by rustc.
#
# Output: src-tauri/binaries/envk-cli-<target-triple>[.exe] (gitignored),
# exactly the name tauri.conf.json's externalBin `binaries/envk-cli`
# requires. The binary is CGO-free and version-stamped from
# coreproc.CLIVersion, so `--version` (2.5.0 today) keeps satisfying the
# desktop's bundled-version check.
#
# The upstream `envkey-source` sidecar is NOT touched here: it stays the
# pinned upstream artifact fetched by `fetch_sidecars.sh --source-only` (that
# tool was not ported to Go) and is installed under the fork name
# `envk-source`. The Go CLI needs no sha256 pin — it is built from
# the checked-out source; `go version -m` on the output is the provenance check.
#
# Native targets are executed (`--version`) as a runtime proof; cross-targets
# get the static build-metadata proof (GOOS/GOARCH/CGO_ENABLED).
set -euo pipefail

REPO_ROOT=$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)
CLI_DIR="$REPO_ROOT/public/app/client/cli"
CLIENT_GO="$CLI_DIR/internal/coreproc/client.go"
BIN_DIR="$REPO_ROOT/src-tauri/binaries"

TARGET=${1:-$(rustc -vV | sed -n 's/^host: //p')}
EXE=""
case "$TARGET" in
  x86_64-unknown-linux-gnu)  GOOS=linux   GOARCH=amd64 ;;
  aarch64-unknown-linux-gnu) GOOS=linux   GOARCH=arm64 ;;
  x86_64-apple-darwin)       GOOS=darwin  GOARCH=amd64 ;;
  aarch64-apple-darwin)      GOOS=darwin  GOARCH=arm64 ;;
  x86_64-pc-windows-msvc)    GOOS=windows GOARCH=amd64; EXE=.exe ;;
  *) echo "build_sidecar: unsupported target triple: $TARGET" >&2; exit 1 ;;
esac

command -v go >/dev/null || { echo "build_sidecar: go is required" >&2; exit 1; }

# Single source of the CLI version: the variable the release artifacts stamp
# too (scripts/release/build_cli_artifacts.sh parses the same literal).
VERSION=$(sed -n 's/^var CLIVersion = "\([^"]*\)"$/\1/p' "$CLIENT_GO")
[ -n "$VERSION" ] || { echo "build_sidecar: cannot parse coreproc.CLIVersion from $CLIENT_GO" >&2; exit 1; }

OUT="$BIN_DIR/envk-cli-$TARGET$EXE"
mkdir -p "$BIN_DIR"
STAGE="$BIN_DIR/.envk-cli-$TARGET.$$$EXE"
trap 'rm -f "$STAGE"' EXIT

echo "building Go CLI for $TARGET (GOOS=$GOOS GOARCH=$GOARCH, CGO_ENABLED=0)" >&2
(
  cd "$CLI_DIR"
  CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" go build \
    -trimpath \
    -ldflags "-s -w -X github.com/envkey/envkey/public/app/client/cli/internal/coreproc.CLIVersion=$VERSION" \
    -o "$STAGE" .
)

# Static provenance: the bytes must be the target we asked for, CGO-free.
# (The version stamp is a linker setting, so `go version -m` does not list it;
# the native `--version` check below is the runtime proof of the stamp.)
BUILD_INFO=$(go version -m "$STAGE")
for want in "CGO_ENABLED=0" "GOOS=$GOOS" "GOARCH=$GOARCH"; do
  grep -qF "$want" <<<"$BUILD_INFO" \
    || { echo "build_sidecar: build metadata lacks $want" >&2; exit 1; }
done

chmod 755 "$STAGE"
mv "$STAGE" "$OUT"

# Runtime proof where the host can execute the target. The CI linux leg runs
# this; cross-built mac/windows binaries are PENDING-HOST by design.
if [ "$TARGET" = "$(rustc -vV | sed -n 's/^host: //p')" ]; then
  REPORTED=$("$OUT" --version)
  [ "$REPORTED" = "$VERSION" ] \
    || { echo "build_sidecar: $OUT reports '$REPORTED', expected '$VERSION'" >&2; exit 1; }
  echo "runtime: $OUT --version -> $REPORTED" >&2
fi

echo "staged $OUT"
