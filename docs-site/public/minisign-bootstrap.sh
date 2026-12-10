#!/usr/bin/env bash
# Shared minisign bootstrap for the envk installers.
#
# Served at https://env-k.dev/minisign-bootstrap.sh and fetched only when an
# installer cannot find minisign locally. Source it, then call resolve_minisign;
# the result is MINISIGN_BIN. The caller must set TMP_DIR (its cleanup trap then
# removes the bootstrap) and may set PLATFORM / ARCH; otherwise they are derived
# from uname. Nothing is installed system-wide.
#
# Trust: this script comes from the same origin as the installer itself. The
# downloaded minisign release is additionally pinned by version and SHA-256.

MINISIGN_VERSION=2.0.1
MINISIGN_LINUX_URL="https://github.com/jedisct1/minisign/releases/download/${MINISIGN_VERSION}/minisign-${MINISIGN_VERSION}-linux.tar.gz"
MINISIGN_LINUX_SHA256=a6e6f0eb5affcd13b730fcd04acc0537c9260ef03eee0b510af2c35255c4273d
MINISIGN_MACOS_URL="https://github.com/jedisct1/minisign/releases/download/${MINISIGN_VERSION}/minisign-${MINISIGN_VERSION}-macos.zip"
MINISIGN_MACOS_SHA256=ee31659a00637be255009ebfe056a3cd99d7fce08bc4e48dfdabf7e89c95aea6
MINISIGN_WIN64_URL="https://github.com/jedisct1/minisign/releases/download/${MINISIGN_VERSION}/minisign-${MINISIGN_VERSION}-win64.zip"
MINISIGN_WIN64_SHA256=c96dba875b7b8ad9c0e5f1341182ee1854f03f8b0315dfd7faa39a9770297bf9

# sha256_verify FILE EXPECTED — coreutils on Linux/Git Bash, shasum on macOS.
sha256_verify () {
  if command -v sha256sum > /dev/null 2>&1; then
    printf '%s  %s\n' "$2" "$1" | sha256sum -c - > /dev/null
  elif command -v shasum > /dev/null 2>&1; then
    printf '%s  %s\n' "$2" "$1" | shasum -a 256 -c - > /dev/null
  else
    echo "Error: sha256sum or shasum is required to verify the minisign bootstrap." >&2
    return 1
  fi
}

minisign_platform () {
  case "${PLATFORM:-$(uname -s)}" in
    linux|Linux) echo linux ;;
    darwin|Darwin) echo darwin ;;
    windows|CYGWIN*|MINGW*|MSYS*) echo windows ;;
    *) return 1 ;;
  esac
}

minisign_arch () {
  case "${ARCH:-$(uname -m)}" in
    amd64|x86_64) echo amd64 ;;
    arm64|aarch64) echo arm64 ;;
    *) return 1 ;;
  esac
}

bootstrap_minisign () {
  [ -n "${TMP_DIR:-}" ] || { echo "Error: TMP_DIR must be set before sourcing the minisign bootstrap." >&2; exit 1; }
  platform=$(minisign_platform) || { echo "Error: unsupported platform for the minisign bootstrap." >&2; exit 1; }
  arch=$(minisign_arch) || { echo "Error: unsupported architecture for the minisign bootstrap." >&2; exit 1; }
  case "$arch" in
    amd64) ms_dir=x86_64 ;;
    arm64) ms_dir=aarch64 ;;
  esac

  echo "minisign not found; fetching the pinned static binary ${MINISIGN_VERSION}" >&2
  case "$platform" in
    linux)
      ms_file="$TMP_DIR/minisign-linux.tar.gz"
      curl -fsSL -o "$ms_file" "$MINISIGN_LINUX_URL" \
        || { echo "Error: failed to download $MINISIGN_LINUX_URL" >&2; exit 1; }
      sha256_verify "$ms_file" "$MINISIGN_LINUX_SHA256" \
        || { echo "Error: minisign bootstrap checksum mismatch -- refusing to continue." >&2; exit 1; }
      tar -xzf "$ms_file" -C "$TMP_DIR"
      MINISIGN_BIN="$TMP_DIR/minisign-linux/$ms_dir/minisign"
      ;;
    darwin)
      # The macOS asset is a universal x86_64+arm64 binary.
      ms_file="$TMP_DIR/minisign-macos.zip"
      curl -fsSL -o "$ms_file" "$MINISIGN_MACOS_URL" \
        || { echo "Error: failed to download $MINISIGN_MACOS_URL" >&2; exit 1; }
      sha256_verify "$ms_file" "$MINISIGN_MACOS_SHA256" \
        || { echo "Error: minisign bootstrap checksum mismatch -- refusing to continue." >&2; exit 1; }
      command -v unzip > /dev/null 2>&1 || { echo "Error: unzip is required to extract the minisign bootstrap." >&2; exit 1; }
      unzip -q -o "$ms_file" -d "$TMP_DIR/minisign-macos"
      MINISIGN_BIN="$TMP_DIR/minisign-macos/minisign"
      ;;
    windows)
      ms_file="$TMP_DIR/minisign-win64.zip"
      curl -fsSL -o "$ms_file" "$MINISIGN_WIN64_URL" \
        || { echo "Error: failed to download $MINISIGN_WIN64_URL" >&2; exit 1; }
      sha256_verify "$ms_file" "$MINISIGN_WIN64_SHA256" \
        || { echo "Error: minisign bootstrap checksum mismatch -- refusing to continue." >&2; exit 1; }
      command -v unzip > /dev/null 2>&1 || { echo "Error: unzip is required to extract the minisign bootstrap." >&2; exit 1; }
      unzip -q -o "$ms_file" -d "$TMP_DIR/minisign-win64"
      MINISIGN_BIN="$TMP_DIR/minisign-win64/minisign-win64/$ms_dir/minisign.exe"
      ;;
  esac
  chmod 0755 "$MINISIGN_BIN"
  if ! "$MINISIGN_BIN" -v > /dev/null 2>&1; then
    echo "Error: the downloaded minisign binary does not run." >&2
    exit 1
  fi
}

# resolve_minisign leaves MINISIGN_BIN set. An existing installation wins;
# otherwise the pinned static binary is fetched and checksum-verified.
resolve_minisign () {
  if command -v minisign > /dev/null 2>&1; then
    MINISIGN_BIN=$(command -v minisign)
    return 0
  fi
  bootstrap_minisign
}
