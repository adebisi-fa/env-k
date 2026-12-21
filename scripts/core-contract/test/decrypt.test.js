const test = require("node:test");
const assert = require("node:assert");
const crypto = require("node:crypto");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { spawnSync } = require("node:child_process");
const nacl = require("tweetnacl");
const naclUtil = require("tweetnacl-util");

test("decrypt_capture unwraps user keys and env blobs", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "core-contract-decrypt-"));
  const device = nacl.box.keyPair();
  const sender = nacl.box.keyPair();
  const symmetric = "0123456789abcdef0123456789abcdef";
  const nonce = nacl.randomBytes(24);
  const wrapped = nacl.box(naclUtil.decodeUTF8(symmetric), nonce, device.publicKey, sender.secretKey);
  const stateKey = "fedcba9876543210fedcba9876543210";
  const blobNonce = nacl.randomBytes(24);
  const derive = (key) => crypto.createHash("sha256").update(key).digest();
  const blob = nacl.secretbox(naclUtil.decodeUTF8(JSON.stringify({ X: { val: "one" } })), blobNonce, derive(symmetric));
  const metaNonce = nacl.randomBytes(24);
  const metaBlob = nacl.secretbox(naclUtil.decodeUTF8(JSON.stringify({ variables: { X: {} } })), metaNonce, derive(stateKey));

  const state = {
    defaultAccountId: "user-1",
    orgUserAccounts: { "user-1": {
      deviceId: "dev-1",
      privkey: { keys: { encryptionKey: naclUtil.encodeBase64(device.secretKey) } },
    } },
    // Keys the core already holds are not on the wire on a normal commit.
    envs: { "env||meta": { key: stateKey } },
  };
  const body = {
    action: { type: "envkey/api/UPDATE_ENVS" },
    payload: {
      keys: { users: { "user-1": { "dev-1": { app: { environments: { env: { env: {
        data: naclUtil.encodeBase64(wrapped),
        nonce: naclUtil.encodeBase64(nonce),
        encryptedByPubkey: { keys: { encryptionKey: naclUtil.encodeBase64(sender.publicKey) } },
      } } } } } } } },
      blobs: { app: { environments: { env: {
        env: { data: naclUtil.encodeBase64(blob), nonce: naclUtil.encodeBase64(blobNonce) },
        meta: { data: naclUtil.encodeBase64(metaBlob), nonce: naclUtil.encodeBase64(metaNonce) },
      } } } },
    },
  };
  const stateFile = path.join(dir, "state.json");
  const logFile = path.join(dir, "requests.log");
  const outFile = path.join(dir, "out.json");
  fs.writeFileSync(stateFile, JSON.stringify(state));
  fs.writeFileSync(logFile, JSON.stringify({ b: JSON.stringify(body) }) + "\n");
  const res = spawnSync(process.execPath, [path.join(__dirname, "..", "decrypt_capture.js"),
    "--requests", logFile, "--state", stateFile, "--out", outFile], { encoding: "utf8" });
  assert.equal(res.status, 0, res.stderr);
  const out = JSON.parse(fs.readFileSync(outFile, "utf8"));
  assert.equal(out.requests[0].userKeys.length, 1);
  assert.deepEqual(out.requests[0].blobs.map((b) => b.path), ["app/environments/env/env", "app/environments/env/meta"]);
  assert.deepEqual(out.requests[0].blobs[0].plain, { X: { val: "one" } });
  assert.deepEqual(out.requests[0].blobs[1].plain, { variables: { X: {} } });
});
