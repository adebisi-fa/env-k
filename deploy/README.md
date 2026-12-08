# deploy/

Deployment artifacts for the envk fork. The docs explain each path end to end;
this tree holds the files they reference.

| Path | What |
| --- | --- |
| `docker/Dockerfile.server` | API server image (multi-stage Go → alpine, non-root, `/health` healthcheck). `migrate` runs as `command: ["migrate"]` on the same image. |
| `docker/Dockerfile.web` | Web UI image (webpack build → nginx on :8080). Preview status: browser pairing needs `web-access-core`. |
| `docker/compose.yaml` | Quickstart stack: MySQL 8.4 + one-shot migrate + server; `web` behind the `web` profile. Copy `.env.example` to `.env`. |
| `k8s/envk.yaml` | Single-file manifest for external MySQL: Secret, ConfigMap, Deployment with a migrate init container (1 replica — WS fan-out is in-process), Service, commented Ingress. |
| `web/` | Static-hosting pack for the UI bundle: `nginx.conf` (Docker) plus `vercel.json`, `netlify.toml`, `_redirects`, `_headers` for Vercel / Netlify / Cloudflare Pages / Surge. `scripts/build_web_dist.sh` produces the publishable `web-dist/`. |

Signed binary releases (no containers) stay documented in
[`docs/server-go-deploy.md`](../docs/server-go-deploy.md).
