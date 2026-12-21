#!/usr/bin/env bash
# envk parity harness — bring up the local community API stack via the
# public/scripts harness scripts (idempotent). Safe to re-run.
#
# Linux adaptations over the Mac-oriented harness scripts (documented in README):
#  - proxy conf inside the ephemeral nginx container: host.docker.internal -> bridge gateway
#  - /etc/hosts entry for localdev-community.envkey.com (sudo, appended once)
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PUBLIC=$(cd "$HERE/../../public" && pwd)

# 1. MySQL (public/scripts/create_db + start_dbs)
if ! docker ps --format '{{.Names}}' | grep -qx envkey_community_mysql8; then
  if docker ps -a --format '{{.Names}}' | grep -qx envkey_community_mysql8; then
    "$PUBLIC/scripts/start_dbs"
  else
    "$PUBLIC/scripts/create_db"
  fi
fi
until docker exec envkey_community_mysql8 mysqladmin ping -h 127.0.0.1 --silent >/dev/null 2>&1; do
  sleep 2
done

# 2. HTTPS local proxy (public/scripts/start_local_proxy: mkcert + nginx on 2999)
if ! docker ps --format '{{.Names}}' | grep -qx nginx-https-local; then
  "$PUBLIC/scripts/start_local_proxy"
fi
# Linux adaptation: the proxy conf's proxy_pass host.docker.internal cannot be
# resolved by nginx's resolver on Linux docker. Patch a COPY of the proxy conf
# (never the tracked repo file, never a mounted dir under a running container)
# and run the proxy against that copy.
GW=$(docker network inspect bridge --format '{{range .IPAM.Config}}{{.Gateway}}{{end}}')
PROXY_CONF="$HERE/.state/proxy-config"
NEED_PROXY=0
if [ ! -f "$PROXY_CONF/localdev-community.envkey.com.conf" ]; then
  rm -rf "$PROXY_CONF"
  mkdir -p "$PROXY_CONF"
  cp "$PUBLIC/resources/local_proxy/config/"*.conf "$PROXY_CONF/"
  sed -i "s/host.docker.internal/$GW/g" "$PROXY_CONF"/*.conf
  NEED_PROXY=1
fi
if ! docker inspect nginx-https-local \
  --format '{{range .Mounts}}{{.Source}} {{end}}' 2>/dev/null | grep -q "$PROXY_CONF"; then
  NEED_PROXY=1
fi
if ! docker ps --format '{{.Names}}' | grep -qx nginx-https-local; then
  NEED_PROXY=1
fi
if [ "$NEED_PROXY" = 1 ]; then
  docker rm -f nginx-https-local >/dev/null 2>&1 || true
  docker run -d --name=nginx-https-local -p 2999:443 \
    -e VIRTUAL_HOST=localdev-community.envkey.com \
    --add-host host.docker.internal:host-gateway \
    -v "$PUBLIC/resources/local_proxy/certs":/etc/nginx/certs \
    -v "$PROXY_CONF":/etc/nginx/conf.d \
    -v /var/run/docker.sock:/tmp/docker.sock:ro \
    jwilder/nginx-proxy:0.9.0 >/dev/null
fi

# 3. host resolution for localdev-community.envkey.com (host-side seed script)
if ! grep -q localdev-community.envkey.com /etc/hosts; then
  echo "127.0.0.1 localdev-community.envkey.com" | sudo tee -a /etc/hosts >/dev/null
fi

# 4. API (public/scripts/start_api_community_dev -> express runtime on 3014)
if ! curl -sf --max-time 5 http://localhost:3014/ >/dev/null 2>&1; then
  # setsid -f double-forks, so up.sh returns without waiting on npm; the child
  # records its own pid before exec.
  (cd "$PUBLIC/app/api/runtimes/express" &&
    PATH="$HERE/.bin:$PATH" \
    setsid -f sh -c 'echo $$ > "$1"; exec npm run start' sh "$HERE/.state/api.pid" \
      > /tmp/envkey-parity-api.log 2>&1 < /dev/null)
fi
for _ in $(seq 1 90); do
  curl -sf --max-time 5 http://localhost:3014/ >/dev/null 2>&1 && break
  sleep 2
done
curl -sf --max-time 10 http://localhost:3014/ | grep -q "API OK"
for _ in $(seq 1 30); do
  curl -sfk --max-time 5 --resolve localdev-community.envkey.com:2999:127.0.0.1 \
    https://localdev-community.envkey.com:2999/ | grep -q "API OK" && break
  sleep 2
done
curl -sfk --max-time 10 --resolve localdev-community.envkey.com:2999:127.0.0.1 \
  https://localdev-community.envkey.com:2999/ | grep -q "API OK"
echo "community API healthy: http://localhost:3014 (API OK) + https://localdev-community.envkey.com:2999 (API OK)"
