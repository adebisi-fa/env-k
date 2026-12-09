#!/usr/bin/env node
// Decrypt a Go-written org archive with the TS crypto stack (tweetnacl), so the
// EXPORT_ORG writer is proven readable by the TS tooling, not just by Go.
//
// usage: node decrypt_archive.js <archive.json> <key.txt> [expected-substring...]
const fs = require("fs");
const crypto = require("crypto");
const nacl = require("../../node_modules/tweetnacl");
const util = require("../../node_modules/tweetnacl-util");

const [, , archivePath, keyPath, ...expected] = process.argv;
if (!archivePath || !keyPath) {
  console.error("usage: decrypt_archive.js <archive.json> <key.txt> [expected...]");
  process.exit(2);
}

const encrypted = JSON.parse(fs.readFileSync(archivePath, "utf8"));
const key = fs.readFileSync(keyPath, "utf8").trim();
const derived = crypto.createHash("sha256").update(key).digest();
const plain = nacl.secretbox.open(
  util.decodeBase64(encrypted.data),
  util.decodeBase64(encrypted.nonce),
  new Uint8Array(derived)
);
if (!plain) {
  console.error("decrypt failed: not readable by TS secretbox");
  process.exit(1);
}
let archive;
try {
  archive = JSON.parse(util.encodeUTF8(plain));
} catch (err) {
  console.error("decrypted payload is not JSON:", err.message);
  process.exit(1);
}
if (!archive.org || !Array.isArray(archive.apps)) {
  console.error("decrypted archive is missing org/apps");
  process.exit(1);
}
const text = JSON.stringify(archive);
for (const needle of expected) {
  if (!text.includes(needle)) {
    console.error(`decrypted archive does not contain ${needle}`);
    process.exit(1);
  }
}
process.stdout.write(JSON.stringify(archive, null, 2) + "\n");
