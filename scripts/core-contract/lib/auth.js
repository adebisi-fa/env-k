// Shared sandbox auth for the core-contract harness.
// Mirrors scripts/parity/record_signed_payloads.js: derive the core-process
// token from the sandbox device key without running the CLI.
const fs = require("fs");
const path = require("path");
const crypto = require("crypto");
const nacl = require("tweetnacl");
const naclUtil = require("tweetnacl-util");

const CORE_PROC_AUTH_TOKEN =
  "envkey-core-process-auth-34e710d499b12d3a0bdb7bf5b3b038ea";

const configDir = (home) => path.join(home, ".config", "envkey");

const readDeviceKey = (home) => {
  const dir = configDir(home);
  let deviceKey;
  for (const file of fs.readdirSync(dir)) {
    if (!file.endsWith(".json")) continue;
    const contents = fs.readFileSync(path.join(dir, file));
    let parsed;
    try {
      parsed = JSON.parse(contents.toString("utf8"));
    } catch (err) {
      const iv = contents.subarray(0, 16);
      const password = crypto.pbkdf2Sync(
        "7d359d90209b490b9771c3658543a06d",
        iv.toString(),
        10000,
        32,
        "sha512"
      );
      const decipher = crypto.createDecipheriv("aes-256-cbc", password, iv);
      parsed = JSON.parse(
        Buffer.concat([
          decipher.update(contents.subarray(17)),
          decipher.final(),
        ]).toString("utf8")
      );
    }
    if (parsed["root-device-key"]) deviceKey = parsed["root-device-key"];
  }
  if (!deviceKey || !deviceKey.auth) {
    throw new Error(`no sandbox device key under ${dir}`);
  }
  return deviceKey;
};

const coreToken = (home) => {
  const key = crypto
    .createHash("sha256")
    .update(readDeviceKey(home).auth)
    .digest();
  const nonce = nacl.randomBytes(24);
  const encrypted = nacl.secretbox(
    naclUtil.decodeUTF8(CORE_PROC_AUTH_TOKEN),
    nonce,
    key
  );
  return naclUtil.encodeBase64(
    naclUtil.decodeUTF8(
      JSON.stringify({
        data: naclUtil.encodeBase64(encrypted),
        nonce: naclUtil.encodeBase64(nonce),
      })
    )
  );
};

const authHeaders = (home, mode) => {
  const token = coreToken(home);
  if (mode === "bearer") {
    return { authorization: `Bearer ${token}` };
  }
  return { "user-agent": `EnvKey-Client|Node|${token}` };
};

module.exports = { authHeaders, coreToken, readDeviceKey, configDir };
