#!/usr/bin/env bash
# envk docker build — no repo checkout needed.
#
#   curl -fsSL https://env-k.dev/docker/build.sh | bash -s -- <target>
#
# Targets:
#   server    build the envk-server image (API + web UI at /ui/)
#   web-ui    build the standalone envk-web image (nginx serving the UI bundle)
#   compose   fetch the compose stack (MySQL + migrations + server) into ./docker
#
# Everything comes from the signed-release pull bundle
# (https://env-k.dev/docker/envk-docker_latest.tar.gz: the Dockerfiles,
# compose.yaml, .env.example and the minisign public keys they verify
# against). The images themselves fetch the signed server-v* / web-ui-v*
# release artifacts during the build — this script only moves files and
# invokes docker.
#
# Options:
#   --dir DIR              where to extract the bundle (default: current dir)
#   --bundle URL           bundle override (mirror / local file:// URL)
#   --server-version VER   pin the envk-server release (default: newest)
#   --ui-version VER       pin the envk-web-ui release (default: newest)
set -euo pipefail

BUNDLE_URL=${ENVK_DOCKER_BUNDLE_URL:-https://env-k.dev/docker/envk-docker_latest.tar.gz}
DIR=$PWD
SERVER_VERSION=
UI_VERSION=

target=${1:-}
shift || true
while [ $# -gt 0 ]; do
  case "$1" in
    --dir) DIR=$2; shift 2 ;;
    --bundle) BUNDLE_URL=$2; shift 2 ;;
    --server-version) SERVER_VERSION=$2; shift 2 ;;
    --ui-version) UI_VERSION=$2; shift 2 ;;
    *) echo "build.sh: unknown option '$1'" >&2; exit 1 ;;
  esac
done

case "$target" in server|web-ui|compose) ;; *)
  sed -n '2,15p' "$0" >&2; exit 1 ;;
esac
command -v docker >/dev/null || { echo "build.sh: docker is required" >&2; exit 1; }

mkdir -p "$DIR"
tar -xzf <(curl -fsSL "$BUNDLE_URL") -C "$DIR"
root="$DIR"
[ -f "$root/docker/compose.yaml" ] || root="$root/docker"

# compose.yaml hard-caps the port env vars (":?required"); supply defaults so
# the stack comes up without a .env, exactly like the repo quickstart's copy.
if [ -f "$root/docker/.env.example" ] && [ ! -f "$root/docker/.env" ]; then
  cp "$root/docker/.env.example" "$root/docker/.env"
fi

extra_args=()
[ -n "$SERVER_VERSION" ] && extra_args+=(--build-arg "SERVER_VERSION=$SERVER_VERSION")
[ -n "$UI_VERSION" ] && extra_args+=(--build-arg "UI_VERSION=$UI_VERSION")

case "$target" in
  server)
    docker build -f "$root/docker/Dockerfile.server" "${extra_args[@]+"${extra_args[@]}"}" -t envk-server "$root"
    echo "built envk-server — see the docs for the run + migrate commands."
    ;;
  web-ui)
    docker build -f "$root/docker/Dockerfile.web" "${extra_args[@]+"${extra_args[@]}"}" -t envk-web "$root"
    echo "built envk-web — docker run -p 127.0.0.1:8080:8080 envk-web"
    ;;
  compose)
    echo "compose stack in $root/docker (.env created from .env.example)."
    if [ -f "$root/docker/.env" ] && grep -q 'change-me' "$root/docker/.env"; then
      echo "edit $root/docker/.env (passwords + COMMUNITY_AUTH_HASH), then:"
      echo "  cd $root/docker && docker compose up -d --build"
    else
      (cd "$root/docker" && docker compose up -d --build)
    fi
    ;;
esac
