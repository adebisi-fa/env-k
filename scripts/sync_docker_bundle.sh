#!/usr/bin/env bash
# sync_docker_bundle.sh — regenerate the docker bundle the docs site serves.
#
# The bundle lets operators build the envk docker images without cloning the
# repo: it carries exactly what the Dockerfiles need — the build files from
# deploy/docker plus the two minisign public keys they COPY (repo root, so
# the repo-root build context and compose's context: ../.. both resolve).
#
# Layout inside envk-docker_latest.tar.gz:
#   docker/Dockerfile.server Dockerfile.web compose.yaml .env.example
#   deploy/web/nginx.conf
#   minisign-server.pub minisign-fork.pub
#
# Served at https://env-k.dev/docker/envk-docker_latest.tar.gz by docs-deploy;
# docs_check.sh re-runs this script and fails on any byte drift.
#
# Usage: scripts/sync_docker_bundle.sh
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(cd "$HERE/.." && pwd)
OUT=${1:-$ROOT/docs-site/public/docker}

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/docker" "$OUT"
cp "$ROOT"/deploy/docker/{Dockerfile.server,Dockerfile.web,compose.yaml,.env.example} "$stage/docker/"
# Dockerfile.web COPYs the SPA nginx config from the repo-root path; carry it
# at the same path so one Dockerfile serves both contexts (repo root, bundle).
mkdir -p "$stage/deploy/web"
cp "$ROOT/deploy/web/nginx.conf" "$stage/deploy/web/"
cp "$ROOT"/minisign-server.pub "$ROOT"/minisign-fork.pub "$stage/"

# reproducible bytes: sorted entries, zeroed mtimes (GNU tar), gzip -n
tar --sort=name --mtime='@0' --owner=0 --group=0 -cf - -C "$stage" docker deploy \
  minisign-server.pub minisign-fork.pub | gzip -n > "$OUT/envk-docker_latest.tar.gz"

cp "$ROOT/deploy/docker/build.sh" "$OUT/build.sh"
chmod 0755 "$OUT/build.sh"
echo "sync_docker_bundle: $OUT/envk-docker_latest.tar.gz ($(sha256sum "$OUT/envk-docker_latest.tar.gz" | cut -d' ' -f1))"
