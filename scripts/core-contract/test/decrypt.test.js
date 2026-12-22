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
  const unknownNonce = nacl.randomBytes(24);
  const unknownBlob = nacl.secretbox(naclUtil.decodeUTF8("{}"), unknownNonce, derive("unknown-key-0123456789"));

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
        inherits: { data: naclUtil.encodeBase64(unknownBlob), nonce: naclUtil.encodeBase64(unknownNonce) },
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
  assert.deepEqual(out.requests[0].opaqueBlobs, ["app/environments/env/inherits"]);
});

test("decrypt_capture opens keyables and records other recipients", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "core-contract-keyable-"));
  const device = nacl.box.keyPair();
  const envkey = nacl.box.keyPair();
  const symmetric = "abcdef0123456789abcdef0123456789";
  const nonce = nacl.randomBytes(24);
  const wrapped = nacl.box(naclUtil.decodeUTF8(symmetric), nonce, device.publicKey, device.secretKey);
  const keyableNonce = nacl.randomBytes(24);
  const keyable = nacl.box(naclUtil.decodeUTF8(symmetric), keyableNonce, envkey.publicKey, device.secretKey);
  const envkeyEncryptionKey = "0123456789abcdefghijkl";
  const privNonce = nacl.randomBytes(24);
  const encryptedPrivkey = nacl.secretbox(
    naclUtil.decodeUTF8(JSON.stringify({
      keys: { encryptionKey: naclUtil.encodeBase64(envkey.secretKey) },
    })),
    privNonce,
    crypto.createHash("sha256").update(envkeyEncryptionKey).digest()
  );
  const state = {
    defaultAccountId: "user-1",
    orgUserAccounts: { "user-1": {
      deviceId: "dev-1",
      privkey: { keys: { encryptionKey: naclUtil.encodeBase64(device.secretKey) } },
    } },
    generatedEnvkeys: { "kp-1": {
      keyableParentId: "kp-1",
      envkeyIdPart: "ek-1",
      encryptionKey: envkeyEncryptionKey,
    } },
  };
  const body = {
    action: { type: "envkey/api/GENERATE_KEY" },
    payload: {
      keyableParentId: "kp-1",
      encryptedPrivkey: {
        data: naclUtil.encodeBase64(encryptedPrivkey),
        nonce: naclUtil.encodeBase64(privNonce),
      },
      keys: {
        users: {
          "user-1": { "dev-1": { app: { locals: { "user-1": { env: {
            data: naclUtil.encodeBase64(wrapped), nonce: naclUtil.encodeBase64(nonce),
          } } } } } },
          "user-2": { "dev-2": { app: { environments: { env: { env: {
            data: naclUtil.encodeBase64(wrapped), nonce: naclUtil.encodeBase64(nonce),
          } } } } } },
        },
        keyableParents: { "kp-1": { generatedEnvkey: { localOverrides: { data: {
          data: naclUtil.encodeBase64(keyable), nonce: naclUtil.encodeBase64(keyableNonce),
        } } } } },
      },
      blobs: {},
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
  const out = JSON.parse(fs.readFileSync(outFile, "utf8")).requests[0];
  assert.equal(out.userKeys[0].key, "<key:1>");
  assert.equal(out.keyables[0].plain, "<key:1>");
  assert.equal(out.keyables[0].path, "keys/keyableParents/<keyableParent>/generatedEnvkey/localOverrides/data");
  assert.deepEqual(out.opaqueUserKeys, ["user-2/dev-2/app/environments/env/env"]);
});
