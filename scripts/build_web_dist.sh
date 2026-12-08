#!/usr/bin/env bash
# Build a publishable static bundle of the envk web UI into web-dist/ for
# Vercel, Netlify, Cloudflare Pages, or Surge — see deploy/web and the docs
# install/web-hosting page.
#
#   scripts/build_web_dist.sh
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

(
  cd "$ROOT/public/app/client/ui"
  NODE_OPTIONS=--openssl-legacy-provider npm run build
)
bash "$ROOT/scripts/assemble_frontend_dist.sh"

rm -rf "$ROOT/web-dist"
cp -r "$ROOT/src-tauri/frontend-dist" "$ROOT/web-dist"
cp "$ROOT/deploy/web/_redirects" "$ROOT/deploy/web/_headers" "$ROOT/web-dist/"
[ -f "$ROOT/deploy/web/vercel.json" ] && cp "$ROOT/deploy/web/vercel.json" "$ROOT/web-dist/"

echo "web-dist ready: $(ls "$ROOT/web-dist" | wc -l) files"
echo "  surge:  npx surge $ROOT/web-dist --domain envk.surge.sh"
echo "  cf:     npx wrangler pages deploy $ROOT/web-dist"
echo "  netlify: npx netlify deploy --dir $ROOT/web-dist --prod"
echo "  vercel:  npx vercel deploy $ROOT/web-dist --prod"
