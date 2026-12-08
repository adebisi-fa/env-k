---
title: Why envk exists
description: EnvKey wound down its hosted cloud service in February 2025. envk is an independent continuation of the self-hosted tooling.
---

EnvKey wound down its hosted EnvKey Cloud service on 1 February 2025. The
product itself was open source, but the managed service that many teams relied
on went away.

envk is an independent fork that continues the self-hosted tooling: the server,
CLI, desktop app, protocol, and SDK path. It exists to keep that work usable and
maintainable, not to compete with the original team.

## A continuation, not a replacement

The goal is continuity. Existing data shapes, client flows, and the developer
experience stay recognizable. Where the fork diverges, it is usually in the
operator story — portable Go binaries, a Tauri desktop app, and release tooling
that can be run and verified independently.

envk does not try to recreate the hosted cloud service. It keeps the
self-hosted core alive and gives it a home.

## What that means in practice

- **Your infrastructure, your data.** The server and MySQL run where you choose.
- **The protocol stays recognizable.** Existing action namespaces and database
  shapes are preserved so clients and tooling can keep working.
- **The brand is independent.** envk has its own name, look, and release
  cadence, while the compatibility contract remains explicit.
- **Upstream gets the credit.** The design and the original implementation came
  from EnvKey and its contributors; the [Upstream](/upstream/) page says thanks
  in full.

> When the hosted service ended, the open-source work did not have to. envk is
> the continuation of the self-hosted pieces for the people who still need them.
