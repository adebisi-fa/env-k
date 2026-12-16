---
name: envk-docker-launch
description: Use when preparing or updating a production Docker image that must load its runtime environment through envk-source and an operator-supplied ENVKEY.
---

# EnvKey Docker Launch

## Overview

The image carries code, never environment. `envk-source` fetches and decrypts
the environment for the `ENVKEY` supplied at container start, then runs the
project's launch command with those variables.

**Core contract:** `envk-source -- <launch command>` is the container command.
`ENVKEY` belongs to the operator at runtime, not to the build.

## Inputs

- Project path and its launch command.
- The production `ENVKEY` (a secret; never read it from, or write it to, a
  tracked file).
- Optional target platform and port.

## Steps

### 1. Read the project before editing

Identify: language/runtime and version, lockfile, production dependency
install, build step, launch command, listening port, non-root user, existing
`Dockerfile`, `compose.yaml`, `.dockerignore`. Use existing project choices
first; change only what production requires.

If a Dockerfile exists, patch it. Keep its base image, build stages, and
dependency layers. Replace only the final runtime command and add the
envk-source install.

### 2. Pin and install envk-source

Resolve the current version once and pin it:

```bash
curl -fsSL https://env-k.dev/source/version.txt
```

Use the signed fork installer in a builder stage. Do not use the old upstream
S3 URL, and do not download an unverified binary.

```dockerfile
FROM debian:bookworm-slim AS envk-source
ARG ENVK_SOURCE_VERSION=2.5.5
RUN apt-get update \
 && apt-get install -y --no-install-recommends bash ca-certificates curl \
 && rm -rf /var/lib/apt/lists/* \
 && curl -fsSL https://env-k.dev/source/install.sh \
  | ENVK_SOURCE_VERSION="$ENVK_SOURCE_VERSION" \
    ENVK_SOURCE_INSTALL_DIR=/usr/local/bin \
    ENVK_SOURCE_PATH_EDIT=0 \
    bash
```

Copy the binary into the runtime stage and create the compatibility alias:

```dockerfile
COPY --from=envk-source /usr/local/bin/envk-source /usr/local/bin/envk-source
RUN ln -sfn envk-source /usr/local/bin/envkey-source
```

The installer verifies the artifact with minisign and fails closed. If the
runtime image has no shell, create the alias in the builder stage and copy both
paths.

### 3. Make it runtime-injected and production-safe

- Final command is exec form:
  `CMD ["envk-source", "--", "<launch>", "<args>"]`.
- `ARG ENVKEY` and `ENV ENVKEY` are forbidden; so is `COPY .env`.
- Exclude secrets from the build context. `.dockerignore` must contain:
  `.env`, `.env.*`, `!.env.example`, `.envkey`, `.git`, and language caches.
- Run as a non-root user, add `STOPSIGNAL SIGTERM` (envk-source forwards it),
  and preserve any existing restart/health configuration.
- Never mount a project `.env` into the working directory: envk-source reads
  `.env`, and an `ENVKEY=` there outranks the operator's runtime value.

Minimal shape for a Node app (adapt base and command to the project):

```dockerfile
# syntax=docker/dockerfile:1
FROM debian:bookworm-slim AS envk-source
ARG ENVK_SOURCE_VERSION=2.5.5
RUN apt-get update \
 && apt-get install -y --no-install-recommends bash ca-certificates curl \
 && rm -rf /var/lib/apt/lists/* \
 && curl -fsSL https://env-k.dev/source/install.sh \
  | ENVK_SOURCE_VERSION="$ENVK_SOURCE_VERSION" \
    ENVK_SOURCE_INSTALL_DIR=/usr/local/bin \
    ENVK_SOURCE_PATH_EDIT=0 \
    bash

FROM node:22-bookworm-slim AS deps
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --omit=dev

FROM node:22-bookworm-slim
ENV NODE_ENV=production
WORKDIR /app
COPY --from=deps /app/node_modules ./node_modules
COPY package.json server.js ./
COPY --from=envk-source /usr/local/bin/envk-source /usr/local/bin/envk-source
RUN ln -sfn envk-source /usr/local/bin/envkey-source
USER node
EXPOSE 3000
STOPSIGNAL SIGTERM
CMD ["envk-source", "--", "npm", "start"]
```

### 4. Verify before calling it done

```bash
docker build -t <app> .
docker run --rm --entrypoint envk-source <app> --version
if docker image inspect <app> --format '{{json .Config.Env}}' | grep -qi 'ENVKEY='; then
  echo "SECRET BAKED"; exit 1
fi
docker run --rm --entrypoint sh <app> -c 'test ! -e /app/.env && echo "no .env"'
docker run --rm -d --name <app>-check --env-file /secure/envkey.env -p 127.0.0.1:3000:3000 <app>
docker logs <app>-check && docker stop <app>-check
```

Confirm the app starts, serves, and logs no fetch error. Start without
`ENVKEY` once: it must fail with `ENVKEY missing`, not start with partial
environment. If no real `ENVKEY` is available, say the fetch step is unverified;
never invent one or claim a successful fetch.

### 5. Hand off

Tell the operator the exact run command, the pinned `ENVK_SOURCE_VERSION`, and
how to upgrade: rebuild with a new pin, then recreate the container. Do not run
`envk-source upgrade` inside the image.

## Common mistakes

| Mistake | Fix |
| --- | --- |
| `ARG ENVKEY` / `ENV ENVKEY` | Pass `ENVKEY` at `docker run --env-file` or orchestrator secret |
| `COPY . .` with `.env` present | Add `.dockerignore`; copy only needed files |
| Upstream `envkey-releases.s3.amazonaws.com` | Use `https://env-k.dev/source/install.sh` |
| Shell-form `CMD envk-source ...` | Use exec-form `CMD ["envk-source", "--", ...]` |
| Running as root | Create/use the image's non-root user |
| Unpinned envk-source | Pin `ENVK_SOURCE_VERSION` and rebuild deliberately |
| Project `.env` mounted at runtime | Keep it out; it can override the operator's `ENVKEY` |
