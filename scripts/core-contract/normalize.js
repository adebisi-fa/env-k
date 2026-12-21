#!/usr/bin/env node
// Normalize a core-contract transcript for comparison: drop volatile fields,
// sort keys, and replace generated ids with stable aliases.
const fs = require("fs");

const ID_KEYS = new Set([
  "id",
  "environmentId",
  "envParentId",
  "keyableParentId",
  "generatedEnvkeyId",
  "environmentRoleId",
  "appRoleId",
  "orgRoleId",
  "userId",
  "deviceId",
  "accountId",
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
]);

const UUID_SOURCE = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}";
const isUuid = (v) => typeof v === "string" && new RegExp(`^${UUID_SOURCE}$`, "i").test(v);
// Generated ids also appear inside composite strings (keyable paths, locals
// ids), so alias those too.
const UUID_EMBEDDED = new RegExp(UUID_SOURCE, "gi");

const normalize = (value, aliases, parentKey = "") => {
  if (Array.isArray(value)) return value.map((v) => normalize(v, aliases, parentKey));
  if (value && typeof value === "object") {
    const out = {};
    const aliasKey = (key) => {
      if (!isUuid(key)) return key;
      if (!aliases.has(key)) aliases.set(key, `<id:${aliases.size + 1}>`);
      return aliases.get(key);
    };
    for (const key of Object.keys(value).sort()) {
      // The runner's per-scenario `state` projection is the state contract;
      // only volatile fields inside action results are dropped.
      // Scenario assertions are the state contract; the full /state projection
      // carries generated graph objects and is not diffed. Changeset payload
      // diffs are not volatile graph patches.
      const volatile = VOLATILE.has(key) && !(key === "diffs" && parentKey === "payload");
      if (volatile) continue;
      out[aliasKey(key)] = normalize(value[key], aliases, key);
    }
    return out;
  }
  if (typeof value === "number" && value > 1e12) return "<timestamp>";
  if (typeof value === "string") {
    if (parentKey === "file") return value.split("/").pop();
    if (isUuid(value) || (ID_KEYS.has(parentKey) && value.length > 8)) {
      if (!aliases.has(value)) aliases.set(value, `<id:${aliases.size + 1}>`);
      return aliases.get(value);
    }
    if (value.match(UUID_EMBEDDED)) {
      return value.replace(UUID_EMBEDDED, (id) => {
        if (!aliases.has(id)) aliases.set(id, `<id:${aliases.size + 1}>`);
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
