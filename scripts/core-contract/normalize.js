#!/usr/bin/env node
// Normalize a core-contract transcript for comparison: drop volatile fields,
// sort keys, and replace generated ids with stable aliases.
const crypto = require("crypto");
const fs = require("fs");

// Graph patches and key rows carry generated key material; compare presence,
// not bytes.
const KEY_MATERIAL = new Set([
  "pubkey",
  "encryptionKey",
  "signingKey",
  "pubkeyId",
  "pubkeyUpdatedAt",
  "signature",
  "encryptedPrivkey",
  "envkeyIdPart",
  "envkeyIdPartHash",
  "envkeyShort",
]);
const VOLATILE = new Set([
  "lastActiveAt",
  "lastAuthAt",
  "createdAt",
  "updatedAt",
  "timestamp",
  "fetchedAt",
  "envsFetchedAt",
  "changesetsFetchedAt",
  "pendingEnvsUpdatedAt",
  "graphUpdatedAt",
  "diffs",
  "expiresAt",
  "state",
  "rootAction",
  "resultAction",
  "state",
  "context",
]);

const UUID_SOURCE = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}";
const isUuid = (v) => typeof v === "string" && new RegExp(`^${UUID_SOURCE}$`, "i").test(v);
// Generated ids also appear inside composite strings (keyable paths, locals
// ids), so alias those too.
const UUID_EMBEDDED = new RegExp(UUID_SOURCE, "gi");
// Stable per-id alias: the same UUID maps to the same placeholder in both
// cores, independent of traversal order.
const idAlias = (id) =>
  `<id:${crypto.createHash("sha256").update(id).digest("hex").slice(0, 8)}>`;

const normalize = (value, aliases, parentKey = "") => {
  if (Array.isArray(value)) return value.map((v) => normalize(v, aliases, parentKey));
  if (value && typeof value === "object") {
    const out = {};
    const aliasKey = (key) => {
      if (isUuid(key)) {
        if (!aliases.has(key)) aliases.set(key, idAlias(key));
        return aliases.get(key);
      }
      return key.replace(UUID_EMBEDDED, (id) => {
        if (!aliases.has(id)) aliases.set(id, idAlias(id));
        return aliases.get(id);
      });
    };
    for (const key of Object.keys(value).sort()) {
      if (key === "ws" && Array.isArray(value.ws)) {
        // Progress frames are documented as not emitted by Go.
        const types = value.ws
          .filter(
            (frame) =>
              !["envActionStatus", "importStatus"].includes(frame?.type) &&
              // Org-socket notifications are timing-dependent background
              // refreshes; the lock broadcast (no accountId) is compared.
              !(frame?.type === "update" && frame.accountId)
          )
          .map((frame) => frame?.type)
          .filter(Boolean);
        // Frame counts depend on TS's pre/final two-phase push; the contract
        // is which push types the core emits.
        out.ws = { types: [...new Set(types)].sort() };
        continue;
      }
      if (key === "state" && parentKey === "scenarios") {
        // Compare resolved env values, not generated graph objects or
        // per-core symmetric keys. This is the state contract.
        const st = value.state ?? {};
        const envs = {};
        for (const composite of Object.keys(st.envs ?? {}).sort()) {
          const entry = st.envs[composite];
          envs[aliasKey(composite)] = {
            env: normalize(entry?.env, aliases, "env"),
          };
        }
        out.state = {
          envs,
          pendingEnvUpdates: normalize(st.pendingEnvUpdates ?? [], aliases, "pendingEnvUpdates"),
        };
        continue;
      }
      // Changeset payload diffs are real variable edits; graph patches are
      // per-core ids and stay out of the diff.
      const isChangesetDiffs =
        key === "diffs" && Object.prototype.hasOwnProperty.call(value, "reverse");
      if (VOLATILE.has(key) && !isChangesetDiffs) continue;
      if (KEY_MATERIAL.has(key) && typeof value[key] === "string") {
        out[aliasKey(key)] = "<key>";
        continue;
      }
      out[aliasKey(key)] = normalize(value[key], aliases, key);
    }
    return out;
  }
  if (typeof value === "number" && value > 1e12) return "<timestamp>";
  if (typeof value === "string") {
    if (parentKey === "file") return value.split("/").pop();
    if (isUuid(value)) {
      if (!aliases.has(value)) aliases.set(value, idAlias(value));
      return aliases.get(value);
    }
    if (value.match(UUID_EMBEDDED)) {
      return value.replace(UUID_EMBEDDED, (id) => {
        if (!aliases.has(id)) aliases.set(id, idAlias(id));
        return aliases.get(id);
      });
    }
  }
  return value;
};

const [input, output] = process.argv.slice(2);
if (!input || !output) {
  console.error("usage: normalize.js IN.json OUT.json");
  process.exit(2);
}
const data = JSON.parse(fs.readFileSync(input, "utf8"));
delete data.core;
const normalized = normalize(data, new Map());
fs.writeFileSync(output, JSON.stringify(normalized, null, 2) + "\n");
