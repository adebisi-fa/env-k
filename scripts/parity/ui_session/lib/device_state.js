// Device state + core-process auth helpers for the UI-session harness.
//
// All crypto here mirrors the frozen TS client:
//   - file store value "local-state": secretbox under sha256(deviceKey.key)
//   - UA auth token: base64(JSON {nonce,data}) where data is secretbox of
//     Client.CORE_PROC_AUTH_TOKEN under sha256(deviceKey.auth).
// Nothing here is used by production code; it only lets a Node replay driver
// authenticate to the core process under test and validate fixture secrets.

const crypto = require("crypto");
const fs = require("fs");
const path = require("path");
const nacl = require("tweetnacl");
const naclUtil = require("tweetnacl-util");

const { loadDeviceKeyFile } = require("./conf");

const CORE_PROC_AUTH_TOKEN =
  "envkey-core-process-auth-34e710d499b12d3a0bdb7bf5b3b038ea";

const sha256 = (buf) =>
  crypto.createHash("sha256").update(buf).digest();

const loadDeviceState = (homeDir, configDir) => {
  const config = configDir || path.join(homeDir, ".config", "envkey");
  const deviceKey = loadDeviceKeyFile(
    path.join(config, "envkey-keystore-fallback.json")
  );
  const store = JSON.parse(
    fs.readFileSync(path.join(config, "envkey-file-store.json"), "utf8")
  );
  const encrypted = store["local-state"];
  if (!encrypted) {
    throw new Error("file store has no local-state entry");
  }
  const opened = nacl.secretbox.open(
    naclUtil.decodeBase64(encrypted.data),
    naclUtil.decodeBase64(encrypted.nonce),
    sha256(Buffer.from(deviceKey.key, "utf8"))
  );
  if (!opened) {
    throw new Error("local-state decryption failed (device key mismatch)");
  }
  return {
    auth: deviceKey.auth,
    key: deviceKey.key,
    localState: JSON.parse(naclUtil.encodeUTF8(opened)),
  };
};

const encryptedAuthToken = (auth) => {
  const nonce = nacl.randomBytes(24);
  const data = nacl.secretbox(
    naclUtil.decodeUTF8(CORE_PROC_AUTH_TOKEN),
    nonce,
    sha256(Buffer.from(auth, "utf8"))
  );
  return Buffer.from(
    JSON.stringify({
      nonce: naclUtil.encodeBase64(nonce),
      data: naclUtil.encodeBase64(data),
    }),
    "utf8"
  ).toString("base64");
};

module.exports = {
  CORE_PROC_AUTH_TOKEN,
  encryptedAuthToken,
  loadDeviceState,
  sha256,
};
