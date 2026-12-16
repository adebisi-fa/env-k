# Design

## Context

`orgUserAccounts[accountId].hostUrl` is the per-account API host. The core builds
every request origin as `https://` + `hostUrl` (`hostURL`/`effectiveHostURL`) and
the org sockets use the same value. One device can store several accounts, each
with its own organization and host, and each account has its own server-side
device record (`g|orgUserDevice|userId|deviceId`) with a device keypair, token,
and trusted-root chain. The local `DeviceKey` only encrypts local state and
derives the pairing token; it is not an organization identity.

Changing the host therefore must not touch keys or ids: authentication
signatures cover token/user/org/device, not the origin, so a migrated database
(the same rows at the new origin) keeps the device valid. A fresh database has
no matching token/device rows and requires invite/device-grant/recovery/sign-in.

## Goals / Non-Goals

**Goals:**
- Repoint one account, or many with `--all`, from the CLI with JSON support.
- Share the change with desktop/browser UI through core state persistence.
- Keep identity material and pending local work; clear only remote cache.
- Reject malformed hosts before writing.

**Non-Goals:**
- Copy the server database, DNS, TLS, or proxy configuration.
- Migrate CLI-key accounts: their host is embedded in the key string.
- Change the default host for brand-new registrations.

## Decisions

- **Core action over file editing.** `envkey/client/SET_ACCOUNT_HOST` lets the
  running core mutate state under its lock, then reuse the existing persister.
  Editing `envkey-file-store.json` directly would race the running core and
  duplicate the encryption envelope.
- **Bulk at the CLI layer.** `--all`/`--from` loop over stored accounts and
  dispatch one core action per account, so mixed-host devices work and each
  result is attributable. `--all` conflicts with `--account`/`--org`.
- **Clear remote cache, keep identity.** Delete graph, graphUpdatedAt,
  signedTrustedRoot, trustedRoot, trustedSessionPubkeys, envs, changesets,
  fetch timestamps, session/fetch errors, and in-flight flags; keep
  pendingEnvUpdates, pendingEnvsUpdatedAt, pendingInvites, import archives, and
  the auth record's crypto fields and token.
- **One normalizer.** `coreproc.NormalizeHost` is shared by the CLI and the core
  action. It accepts `host[:port]` and an optional `https://`, strips the
  scheme, and rejects `http://`, paths, queries, fragments, userinfo, and
  whitespace, because stored hosts are always used with `https://`.
- **Same host is a no-op.** Return `changed: false` without clearing state, so a
  repeated migration command is harmless and idempotent.
- **Reject CLI-key accounts.** `s.auth(accountId)` only resolves org accounts;
  CLI keys carry `id-encryptionKey-host` and must be reissued on the target.

## Risks / Trade-offs

- [User points at a fresh server with copied local state] → the next request
  fails authentication and the docs say to sign in / accept an invite; identity
  material is not lost, so switching back works.
- [Clearing the cache loses unsaved remote data] → pending env updates/invites
  are local intent and are preserved; only fetched cache is dropped.
- [Host normalization rejects legitimate plain-HTTP dev servers] → stored hosts
  are always used with `https://` in this core, so accepting `http://` would
  silently do the wrong thing; local trust can still use `localhost:port` with
  TLS.
