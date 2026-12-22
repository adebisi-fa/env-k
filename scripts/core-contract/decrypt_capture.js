#!/usr/bin/env node
// Decrypt captured API request bodies for comparison. Tier 1 uses a single
// sandbox user device, so every user key row is openable with that device's
// private encryption key. Keyable-parent rows are recorded as opaque paths
// until a scenario supplies the generated envkey private key.
const fs = require("fs");
const crypto = require("crypto");
const nacl = require("tweetnacl");
const naclUtil = require("tweetnacl-util");

const arg = (name, fallback) => {
  const i = process.argv.indexOf(`--${name}`);
  return i >= 0 && process.argv[i + 1] ? process.argv[i + 1] : fallback;
};
const requestsPath = arg("requests");
const statePath = arg("state");
const outPath = arg("out");
if (!requestsPath || !statePath || !outPath) {
  console.error("usage: decrypt_capture.js --requests LOG --state STATE.json --out FILE");
  process.exit(2);
}

const decode = (s) => {
  const normalized = s.replace(/-/g, "+").replace(/_/g, "/");
  const padded = normalized + "=".repeat((4 - (normalized.length % 4)) % 4);
  return naclUtil.decodeBase64(padded);
};

const state = JSON.parse(fs.readFileSync(statePath, "utf8"));
const accountId =
  state.defaultAccountId ?? Object.keys(state.orgUserAccounts ?? {})[0];
const account = state.orgUserAccounts?.[accountId];
if (!account) throw new Error("no account in state");
const deviceId = account.deviceId;
const recipientPriv = decode(account.privkey.keys.encryptionKey);
const recipientPub = nacl.box.keyPair.fromSecretKey(recipientPriv).publicKey;

const openBox = (leaf, senderPubkey, priv = recipientPriv) => {
  if (!leaf?.data || !leaf?.nonce) return null;
  // User keys are sealed by the sandbox device for itself; derive its public
  // key from the stored private key when the wire leaf has no sender. Keyable
  // rows are sealed by the same device for the generated envkey.
  const sender = senderPubkey?.keys?.encryptionKey
    ? decode(senderPubkey.keys.encryptionKey)
    : recipientPub;
  try {
    return naclUtil.encodeUTF8(
      nacl.box.open(decode(leaf.data), decode(leaf.nonce), sender, priv)
    );
  } catch (err) {
    return null;
  }
};

const UUID_RE = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi;
const sortPath = (path) => path.replace(UUID_RE, "<id>");

// Keyable paths differ across cores in the generated envkey id; the keyable
// parent and the envkey role are the stable parts.
const canonicalKeyablePath = (path) => {
  const [prefix, family, ...rest] = path;
  if (family === "keyableParents") {
    const [, , ...tail] = rest;
    return [prefix, family, "<keyableParent>", "generatedEnvkey", ...tail].join("/");
  }
  if (family === "blockKeyableParents") {
    const [blockID, , , ...tail] = rest;
    return [prefix, family, blockID, "<keyableParent>", "generatedEnvkey", ...tail].join("/");
  }
  return path.join("/");
};

// Unwrapped generated-envkey private keys, keyed by keyable parent. A
// GENERATE_KEY request carries the key encrypted with the envkey's own
// encryptionKey; later requests reuse it.
const envkeyPrivs = new Map();

const generatedEnvkeyPriv = (family, rest) => {
  const kpID = family === "keyableParents" ? rest[0] : rest[1];
  return envkeyPrivs.get(kpID);
};

const openSymmetric = (leaf, key) => {
  if (!leaf?.data || !leaf?.nonce) return null;
  try {
    // Shared core crypto: sha256(symmetricKey) is the secretbox key.
    const derived = crypto.createHash("sha256").update(key).digest();
    const plain = nacl.secretbox.open(decode(leaf.data), decode(leaf.nonce), derived);
    return JSON.parse(naclUtil.encodeUTF8(plain));
  } catch (err) {
    return null;
  }
};

const stableStringify = (value) => {
  if (Array.isArray(value)) return JSON.stringify(value.map(stableStringify));
  if (value && typeof value === "object") {
    return `{${Object.keys(value)
      .sort()
      .map((key) => `${JSON.stringify(key)}:${stableStringify(value[key])}`)
      .join(",")}}`;
  }
  return JSON.stringify(value);
};

const walk = (obj, path, visit) => {
  if (!obj || typeof obj !== "object") return;
  if (obj.data && obj.nonce) {
    visit(path, obj);
    return;
  }
  for (const [key, value] of Object.entries(obj)) walk(value, [...path, key], visit);
};

const canonicalUserPath = (path) =>
  path.replace(/\/environments\/([0-9a-f-]{36})(?=\/|$)/i, (match, envID) =>
    state.graph?.[envID] ? match : "/environments/<transientEnvironment>"
  );

const decryptRequest = (body) => {
  const payload = body?.payload ?? body;
  if (!payload || typeof payload !== "object") return null;
  const userEntries = [];
  const keyableEntries = [];
  const opaqueUserKeys = [];
  const opaqueKeyables = [];

  if (payload.keyableParentId && payload.encryptedPrivkey) {
    const encryptionKey =
      state.generatedEnvkeys?.[payload.keyableParentId]?.encryptionKey;
    const unwrapped = encryptionKey
      ? openSymmetric(payload.encryptedPrivkey, encryptionKey)
      : null;
    const secret = unwrapped?.keys?.encryptionKey;
    if (secret) envkeyPrivs.set(payload.keyableParentId, decode(secret));
  }

  walk(payload.keys?.users ?? {}, ["keys", "users"], (path, leaf) => {
    // path = keys, users, <user>, <device>, <envParent>, ...
    if (path[3] !== deviceId) {
      // Other recipients' rows cannot be opened here, but their presence is
      // part of the key-sharing contract.
      opaqueUserKeys.push(canonicalUserPath(path.slice(2).join("/")));
      return;
    }
    const plain = openBox(leaf, leaf.encryptedByPubkey);
    if (plain == null) {
      opaqueUserKeys.push(canonicalUserPath(path.slice(2).join("/")));
      return;
    }
    userEntries.push({ path: canonicalUserPath(path.slice(2).join("/")), raw: plain });
  });

  for (const family of ["keyableParents", "blockKeyableParents"]) {
    walk(payload.keys?.[family] ?? {}, ["keys", family], (path, leaf) => {
      const canonical = canonicalKeyablePath(path);
      const priv = generatedEnvkeyPriv(family, path.slice(2));
      const plain = priv ? openBox(leaf, null, priv) : null;
      if (plain == null) opaqueKeyables.push(canonical);
      else keyableEntries.push({ path: canonical, raw: plain });
    });
  }

  // Symbolic key aliases preserve sharing: parts with the same symmetric key
  // get the same alias, and aliases are assigned in path order so both cores
  // agree even though key bytes are random.
  const aliasByKey = new Map();
  for (const entry of [...userEntries, ...keyableEntries].sort(
    (a, b) =>
      sortPath(a.path).localeCompare(sortPath(b.path)) ||
      a.path.localeCompare(b.path)
  )) {
    if (!aliasByKey.has(entry.raw)) {
      aliasByKey.set(entry.raw, `<key:${aliasByKey.size + 1}>`);
    }
  }
  const alias = (entry) => aliasByKey.get(entry.raw);

  // Commits only distribute newly generated keys, so most blob keys are not on
  // the wire. Use the symmetric keys the core already holds in its state.
  const localKeys = [
    ...Object.values(state.envs ?? {}).map((entry) => entry?.key),
    ...Object.values(state.changesets ?? {}).map((entry) => entry?.key),
  ].filter(Boolean);
  const wireKeys = [...userEntries, ...keyableEntries].map((entry) => entry.raw);
  const candidateKeys = [...new Set([...wireKeys, ...localKeys])];

  const blobs = [];
  const opaqueBlobs = [];
  walk(payload.blobs ?? {}, ["blobs"], (path, leaf) => {
    let opened = false;
    for (const key of candidateKeys) {
      const plain = openSymmetric(leaf, key);
      if (plain != null) {
        // Changeset ids are generated per core; compare their contents.
        const blobPath = path
          .slice(1)
          .join("/")
          .replace(/(\/changesetsById\/)[^/]+(\/data)$/, "$1<changeset>$2");
        blobs.push({ path: blobPath, plain });
        opened = true;
        break;
      }
    }
    if (!opened) opaqueBlobs.push(path.slice(1).join("/"));
  });

  return {
    action: body?.action?.type ?? body?.type ?? "",
    userKeys: userEntries
      .map((entry) => ({ path: entry.path, key: alias(entry) }))
      .sort((a, b) => a.path.localeCompare(b.path)),
    keyables: keyableEntries
      .map((entry) => ({ path: entry.path, plain: alias(entry) }))
      .sort((a, b) => a.path.localeCompare(b.path)),
    blobs: blobs.sort(
      (a, b) =>
        a.path.localeCompare(b.path) ||
        stableStringify(a.plain).localeCompare(stableStringify(b.plain))
    ),
    opaqueUserKeys: opaqueUserKeys.sort(),
    opaqueKeyables: opaqueKeyables.sort(),
    opaqueBlobs: opaqueBlobs.sort(),
  };
};

const lines = fs.readFileSync(requestsPath, "utf8").split("\n").filter(Boolean);
const requests = [];
for (const line of lines) {
  let entry;
  try {
    entry = JSON.parse(line);
  } catch (err) {
    continue;
  }
  let body;
  try {
    body = JSON.parse(entry.b ?? "{}");
  } catch (err) {
    continue;
  }
  const actionName = body?.action?.type ?? body?.type ?? "";
  if (!actionName) continue;
  // Bootstrap/read traffic is asserted through the state projection; compare
  // write payloads only.
  if (["envkey/api/GET_SESSION", "envkey/api/LOAD_INVITE", "envkey/api/ACCEPT_INVITE", "envkey/api/FETCH_ENVS"].includes(actionName)) continue;
  const decrypted = decryptRequest(body);
  if (decrypted) requests.push(decrypted);
}

fs.writeFileSync(outPath, JSON.stringify({ requests }, null, 2) + "\n");
console.log(`decrypted ${requests.length} request(s) -> ${outPath}`);
