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

const isUuid = (v) =>
  typeof v === "string" &&
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(v);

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
      if (VOLATILE.has(key)) continue;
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
    if (value.length > 24 && /^[A-Za-z0-9+/=_-]+$/.test(value)) return "<key>";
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
