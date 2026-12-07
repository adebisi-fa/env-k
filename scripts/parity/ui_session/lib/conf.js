// Read the frozen TS CLI's conf-encrypted device-key fallback file.
//
// The TS CLI (Linux) stores `{auth,key}` in
// `~/.config/envkey/envkey-keystore-fallback.json`, encrypted with conf's
// AES-256-CBC scheme: iv(16) || ':' || ciphertext, PBKDF2-SHA512(10000) over
// the fixed conf integrity key, UTF-8-lossy IV salt. This is the same reader
// `internal/state/devicekey.go` implements; it exists here so the replay
// harness can derive the UA auth token without linking the Go module.

const crypto = require("crypto");
const fs = require("fs");

const CONF_INTEGRITY_KEY = "7d359d90209b490b9771c3658543a06d";
const KDF_ITERATIONS = 10000;

const utf8Lossy = (buf) => buf.toString("utf8");

const decryptConfFile = (path) => {
  const raw = fs.readFileSync(path);
  if (raw.length < 18 || raw[16] != 0x3a) {
    throw new Error(`${path}: unexpected conf encryption format`);
  }
  const iv = raw.subarray(0, 16);
  const ciphertext = raw.subarray(17);
  const password = crypto.pbkdf2Sync(
    CONF_INTEGRITY_KEY,
    utf8Lossy(iv),
    KDF_ITERATIONS,
    32,
    "sha512"
  );
  const decipher = crypto.createDecipheriv("aes-256-cbc", password, iv);
  const plain = Buffer.concat([decipher.update(ciphertext), decipher.final()]);
  return JSON.parse(plain.toString("utf8"));
};

const loadDeviceKeyFile = (path) => {
  const store = decryptConfFile(path);
  const raw = store["root-device-key"];
  if (!raw) {
    throw new Error(`${path}: no root-device-key entry`);
  }
  return typeof raw == "string" ? JSON.parse(raw) : raw;
};

module.exports = { decryptConfFile, loadDeviceKeyFile };
