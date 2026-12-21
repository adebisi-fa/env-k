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

const openBox = (leaf, senderPubkey) => {
  if (!leaf?.data || !leaf?.nonce) return null;
  // Tier 1 user keys are sealed by the sandbox device for itself; derive its
  // public key from the stored private key when the wire leaf has no sender.
  const sender = senderPubkey?.keys?.encryptionKey
    ? decode(senderPubkey.keys.encryptionKey)
    : recipientPub;
  try {
    return naclUtil.encodeUTF8(
      nacl.box.open(decode(leaf.data), decode(leaf.nonce), sender, recipientPriv)
    );
  } catch (err) {
    return null;
  }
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

const walk = (obj, path, visit) => {
  if (!obj || typeof obj !== "object") return;
  if (obj.data && obj.nonce) {
    visit(path, obj);
    return;
  }
  for (const [key, value] of Object.entries(obj)) walk(value, [...path, key], visit);
};

const decryptRequest = (body) => {
  const payload = body?.payload ?? body;
  if (!payload || typeof payload !== "object") return null;
  const keys = [];
  const keymap = new Map();

  walk(payload.keys?.users ?? {}, ["keys", "users"], (path, leaf) => {
    // path = keys, users, <user>, <device>, <envParent>, ...
    if (path[3] !== deviceId) return;
    const sender = leaf.encryptedByPubkey;
    const plain = openBox(leaf, sender);
    if (plain == null) return;
    const composite = path.slice(4).join("/");
    keymap.set(composite, plain);
    keys.push({ path: composite, key: "<key>" });
  });

  // Commits only distribute newly generated keys, so most blob keys are not on
  // the wire. Use the symmetric keys the core already holds in its state.
  const localKeys = [
    ...Object.values(state.envs ?? {}).map((entry) => entry?.key),
    ...Object.values(state.changesets ?? {}).map((entry) => entry?.key),
  ].filter(Boolean);
  const candidateKeys = [...new Set([...keymap.values(), ...localKeys])];

  const blobs = [];
  walk(payload.blobs ?? {}, ["blobs"], (path, leaf) => {
    for (const key of candidateKeys) {
      const plain = openSymmetric(leaf, key);
      if (plain != null) {
        blobs.push({ path: path.slice(1).join("/"), plain });
        break;
      }
    }
  });

  const opaque = [];
  for (const family of ["keyableParents", "blockKeyableParents"]) {
    walk(payload.keys?.[family] ?? {}, ["keys", family], (path) => {
      opaque.push(path.join("/"));
    });
  }

  return {
    action: body?.action?.type ?? body?.type ?? "",
    userKeys: keys.sort((a, b) => a.path.localeCompare(b.path)),
    blobs: blobs.sort((a, b) => a.path.localeCompare(b.path)),
    opaqueKeyables: opaque.sort(),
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
