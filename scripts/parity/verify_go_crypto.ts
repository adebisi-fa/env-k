/**
 * Go -> TS interop verifier for the config-envelope write path.
 *
 * Reads public/sdks/envkey-source/crypto/testdata/go_to_ts.json (written by
 * ENVK_WRITE_GO_CRYPTO_FIXTURE go test ./crypto -run TestWriteGoInteropFixture)
 * and decrypts/verifies every ciphertext with the REAL TS implementation
 * (@core/lib/crypto/inline). Exit code 0 = every check passed.
 *
 * Run: scripts/parity/verify_go_crypto.sh [path-to-fixture]
 */
import * as fs from "fs";
import * as path from "path";
import { codec, misc } from "sjcl";

import {
  decrypt,
  decryptSymmetricWithKey,
  decryptSymmetricWithPassphrase,
  verifyJson,
} from "../../public/app/core/src/lib/crypto/inline";

const KDF_ITERATIONS = 300000;
const deriveKey = (passphrase: string, salt: string): string =>
  codec.base64.fromBits(
    misc.pbkdf2(passphrase, codec.base64.toBits(salt), KDF_ITERATIONS)
  );

const fixturePath =
  process.argv[2] ??
  path.resolve(
    __dirname,
    "../../public/sdks/envkey-source/crypto/testdata/go_to_ts.json"
  );
const fixture = JSON.parse(fs.readFileSync(fixturePath, "utf8"));

let checks = 0;
const fail = (message: string): never => {
  console.error(`FAIL: ${message}`);
  process.exit(1);
};
const expectEqual = (actual: unknown, expected: unknown, label: string) => {
  checks++;
  if (actual !== expected) {
    fail(`${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
  }
};
const expectNull = (actual: unknown, label: string) => {
  checks++;
  if (actual !== null) {
    fail(`${label}: expected decryption failure, got ${JSON.stringify(actual)}`);
  }
};

const keypairs = fixture.keypairs;

// --- box -------------------------------------------------------------------
for (const f of fixture.box) {
  const opened = decrypt({
    encrypted: f.encrypted,
    pubkey: keypairs[f.sender].pubkey,
    privkey: keypairs[f.recipient].privkey,
  });
  expectEqual(opened, f.plaintext, `box ${f.name}`);
  expectNull(
    decrypt({
      encrypted: f.encrypted,
      pubkey: keypairs[f.recipient].pubkey,
      privkey: keypairs[f.recipient].privkey,
    }),
    `box ${f.name} wrong sender`
  );
}
console.log(`OK box fixtures: ${fixture.box.length}`);

// --- symmetric (sha256(key) secretbox) -------------------------------------
for (const f of fixture.symmetric) {
  expectEqual(
    decryptSymmetricWithKey({ encrypted: f.encrypted, encryptionKey: f.key }),
    f.plaintext,
    `symmetric ${f.name}`
  );
  expectNull(
    decryptSymmetricWithKey({ encrypted: f.encrypted, encryptionKey: "wrong-key" }),
    `symmetric ${f.name} wrong key`
  );
}
console.log(`OK symmetric fixtures: ${fixture.symmetric.length}`);

// --- PBKDF2 ----------------------------------------------------------------
for (const f of fixture.kdf) {
  expectEqual(f.iterations, KDF_ITERATIONS, `kdf ${f.name} iterations`);
  expectEqual(deriveKey(f.passphrase, f.salt), f.derivedKey, `kdf ${f.name} derived key`);
}
console.log(`OK kdf vectors: ${fixture.kdf.length} (PBKDF2-HMAC-SHA256, ${KDF_ITERATIONS} rounds)`);

// --- passphrase symmetric --------------------------------------------------
for (const f of fixture.passphrase) {
  expectEqual(
    decryptSymmetricWithPassphrase({ encrypted: f.encrypted, passphrase: f.passphrase }),
    f.plaintext,
    `passphrase ${f.name}`
  );
  expectNull(
    decryptSymmetricWithPassphrase({ encrypted: f.encrypted, passphrase: f.passphrase + "-wrong" }),
    `passphrase ${f.name} wrong passphrase`
  );
}
console.log(`OK passphrase fixtures: ${fixture.passphrase.length}`);

// --- signed trust chain ----------------------------------------------------
for (const f of fixture.signed) {
  const opened = verifyJson({ signed: f.signed, pubkey: keypairs[f.signer].pubkey });
  expectEqual(
    opened === null ? null : JSON.stringify(opened),
    f.dataJson,
    `signed ${f.name}`
  );
}
console.log(`OK signed fixtures: ${fixture.signed.length}`);

// --- config envelopes ------------------------------------------------------
const checkEnvelope = (label: string, envelope: any, keyables: any, plaintexts: any, sender: string) => {
  for (const [composite, key] of Object.entries(envelope.keys as Record<string, string>)) {
    expectEqual(
      decryptSymmetricWithKey({
        encrypted: envelope.blobs[composite],
        encryptionKey: key,
      }),
      plaintexts[composite],
      `${label} blob ${composite}`
    );
  }
  for (const [keyableId, parts] of Object.entries(keyables as Record<string, string[]>)) {
    for (const composite of parts) {
      const wrapped = envelope.wrappedKeys[keyableId]?.[composite];
      if (!wrapped) {
        fail(`${label}: missing wrapper ${keyableId}/${composite}`);
      }
      expectEqual(
        decrypt({
          encrypted: wrapped,
          pubkey: keypairs[sender].pubkey,
          privkey: keypairs[keyableId].privkey,
        }),
        envelope.keys[composite],
        `${label} wrapped key ${keyableId}/${composite}`
      );
    }
  }
};

for (const entry of fixture.envelopes) {
  checkEnvelope("initial", entry.initial, entry.keyables, entry.plaintexts, entry.sender);
  checkEnvelope("rotated", entry.rotated.envelope, entry.keyables, entry.plaintexts, entry.sender);

  for (const composite of entry.rotated.parts as string[]) {
    const oldKey = entry.initial.keys[composite];
    const newKey = entry.rotated.envelope.keys[composite];
    expectEqual(oldKey === newKey, false, `rotation ${composite} key changed`);

    const keyable = (Object.entries(entry.keyables) as [string, string[]][]).find(
      ([, parts]) => parts.includes(composite)
    )?.[0];
    if (!keyable) {
      fail(`rotation ${composite}: no keyable`);
    }

    const unwrappedOld = decrypt({
      encrypted: entry.initial.wrappedKeys[keyable as string][composite],
      pubkey: keypairs[entry.sender].pubkey,
      privkey: keypairs[keyable as string].privkey,
    });
    expectEqual(unwrappedOld, oldKey, `rotation ${composite} old wrapper carries old key`);
    expectNull(
      decryptSymmetricWithKey({
        encrypted: entry.rotated.envelope.blobs[composite],
        encryptionKey: unwrappedOld!,
      }),
      `rotation ${composite} old key must not open rotated blob`
    );

    const unwrappedNew = decrypt({
      encrypted: entry.rotated.envelope.wrappedKeys[keyable as string][composite],
      pubkey: keypairs[entry.sender].pubkey,
      privkey: keypairs[keyable as string].privkey,
    });
    expectEqual(unwrappedNew, newKey, `rotation ${composite} new wrapper carries new key`);
    expectEqual(
      decryptSymmetricWithKey({
        encrypted: entry.rotated.envelope.blobs[composite],
        encryptionKey: unwrappedNew!,
      }),
      entry.plaintexts[composite],
      `rotation ${composite} plaintext unchanged`
    );
  }
}
console.log(
  `OK config envelopes: ${fixture.envelopes.length} (initial + rotated + rotation proof)`
);

console.log(`ALL CHECKS PASSED: ${checks} assertions against TS @core/lib/crypto/inline`);
