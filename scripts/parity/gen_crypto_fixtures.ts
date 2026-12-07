/**
 * Generates public/sdks/envkey-source/crypto/testdata/ts_to_go.json.
 *
 * Uses the REAL TS crypto implementation (@core/lib/crypto/inline) plus the
 * REAL config-key generator (@core/lib/crypto/utils symmetricEncryptionKey),
 * so the Go tests are gated against the oracle, not a reimplementation.
 *
 * Deterministic: keypairs (fixed seeds), KDF vectors (fixed passphrase+salt),
 * plaintexts. Nonce/salt-random: every ciphertext, key string, and wrapped
 * key (24-byte nonces / PBKDF2 salt / 22-char base58 keys). Interop is proven
 * by mutual decryption, never by byte-equal ciphertext.
 *
 * Run: scripts/parity/gen_crypto_fixtures.sh
 */
import * as fs from "fs";
import * as path from "path";
import { createHash } from "crypto";
import { box, sign } from "tweetnacl";
import { encodeBase64 } from "tweetnacl-util";
import { codec, misc } from "sjcl";

import {
  decrypt,
  decryptSymmetricWithKey,
  decryptSymmetricWithPassphrase,
  encrypt,
  encryptSymmetricWithKey,
  encryptSymmetricWithPassphrase,
  signJson,
} from "../../public/app/core/src/lib/crypto/inline";
import { symmetricEncryptionKey } from "../../public/app/core/src/lib/crypto/utils";

type Keypair = { pubkey: any; privkey: any };
type EncryptedData = { data: string; nonce: string };

const KDF_ITERATIONS = 300000;

// Fixed seeds -> fixed synthetic keypairs. Seeds are sha256("envk-crypto-fixture-<name>").
const seededBoxKeypair = (seedB64: string): Keypair => {
  const { publicKey, secretKey } = box.keyPair.fromSecretKey(
    Buffer.from(seedB64, "base64")
  );
  return {
    pubkey: { keys: { encryptionKey: encodeBase64(publicKey), signingKey: "" } },
    privkey: { keys: { encryptionKey: encodeBase64(secretKey), signingKey: "" } },
  };
};
const seededSignKeypair = (seedB64: string): Keypair => {
  const { publicKey, secretKey } = sign.keyPair.fromSeed(
    Buffer.from(seedB64, "base64")
  );
  return {
    pubkey: { keys: { encryptionKey: "", signingKey: encodeBase64(publicKey) } },
    privkey: { keys: { encryptionKey: "", signingKey: encodeBase64(secretKey) } },
  };
};

const keypairs: Record<string, Keypair> = {
  deviceA: seededBoxKeypair("0IA27I3QC/7NL/Gp+uI9mmf7BLUwao0TP+46hw6stKI="),
  deviceB: seededBoxKeypair("3o8DLWp4/wn0lwjIPJHHI1F9AZMJPGWZC6sihRoJEqk="),
  generatedEnvkey1: seededBoxKeypair(
    "OF6M1/hKi8ET/iLDId+KAY1oWCynNhinN1vie7Xzdcc="
  ),
  senderDevice: seededBoxKeypair(
    "5P1qi+JpxXAO6Cv2hRxAmNMr8mVs35h3cyrMHC/lM9U="
  ),
  trustedRootSigner: seededSignKeypair(
    "OcjCTlVfnetHQ5ciFCfyrJhsd7NLKE8/Bs53erPMz8Q="
  ),
};

const boxFixtures: any[] = [];
const addBox = (
  name: string,
  sender: string,
  recipient: string,
  plaintext: string
) => {
  const encrypted = encrypt({
    data: plaintext,
    pubkey: keypairs[recipient].pubkey,
    privkey: keypairs[sender].privkey,
  });
  boxFixtures.push({ name, sender, recipient, plaintext, encrypted });
};

addBox("box-ascii", "senderDevice", "deviceA", "hello from TS box");
addBox(
  "box-unicode",
  "deviceA",
  "deviceB",
  "héllo → 世界 ✓ box payload\nsecond line"
);
addBox(
  "box-json",
  "generatedEnvkey1",
  "senderDevice",
  JSON.stringify({ API_HOST: "https://synthetic.example", COUNT: "3" })
);

const symmetricFixtures: any[] = [];
const addSymmetric = (name: string, key: string, plaintext: string) => {
  symmetricFixtures.push({
    name,
    key,
    plaintext,
    encrypted: encryptSymmetricWithKey({ data: plaintext, encryptionKey: key }),
  });
};
addSymmetric(
  "symmetric-env-json",
  "7fHk2QpR9sVxYbNc3LmTzA",
  JSON.stringify({ API_HOST: "https://synthetic.example", DEBUG: "false" })
);
addSymmetric(
  "symmetric-unicode",
  "B1nQxW8vT4yZcE6hK2pRfD",
  "unicode secret: 日本語 — ünïcödé\nwith newline"
);

// PBKDF2 vectors: fixed passphrase + fixed 24-byte salts; non-random.
const saltFrom = (label: string) =>
  createHash("sha256").update(label).digest().slice(0, 24).toString("base64");
const deriveKey = (passphrase: string, salt: string): string =>
  codec.base64.fromBits(
    misc.pbkdf2(passphrase, codec.base64.toBits(salt), KDF_ITERATIONS)
  );

const kdfVectors = [
  {
    name: "kdf-ascii",
    passphrase: "synthetic correct horse battery staple",
    salt: saltFrom("envk-kdf-salt-ascii"),
  },
  {
    name: "kdf-unicode",
    passphrase: "pässphrase-日本語-✓",
    salt: saltFrom("envk-kdf-salt-unicode"),
  },
].map((v) => ({
  ...v,
  iterations: KDF_ITERATIONS,
  derivedKey: deriveKey(v.passphrase, v.salt),
}));

const passphraseFixtures = [
  {
    name: "passphrase-ascii",
    passphrase: "synthetic passphrase 12345",
    plaintext: JSON.stringify({ keys: { signingKey: "synthetic", encryptionKey: "synthetic" } }),
  },
  {
    name: "passphrase-unicode",
    passphrase: "pässphrase-日本語-✓",
    plaintext: "unicode passphrase payload ✓",
  },
].map((v) => ({
  ...v,
  encrypted: encryptSymmetricWithPassphrase({
    data: v.plaintext,
    passphrase: v.passphrase,
  }),
}));

// Trust-chain style signature (handlers/{crypto,envs}.ts encryptedByTrustChain).
const trustChainData = {
  trustedRoot: { [keypairs.trustedRootSigner.pubkey.keys.signingKey]: "root" },
  trustChain: { deviceA: "signed-by-root" },
};
const signedFixtures = [
  {
    name: "signed-trust-chain",
    signer: "trustedRootSigner",
    data: trustChainData,
    dataJson: JSON.stringify(trustChainData),
    signed: signJson({
      data: trustChainData,
      privkey: keypairs.trustedRootSigner.privkey,
    }),
  },
];

// ---------------------------------------------------------------------------
// Config envelope fixture (envParamsForEnvironments shape).
// ---------------------------------------------------------------------------

const ENV_A = "synthetic-env-a";
const ENV_B = "synthetic-env-b";
const composites = {
  env: `${ENV_A}||env`,
  meta: `${ENV_A}||meta`,
  inherits: `${ENV_A}||inherits`,
  changesets: `${ENV_A}||changesets`,
  override: `${ENV_B}||inheritanceOverrides||${ENV_A}`,
};
const plaintexts: Record<string, string> = {
  [composites.env]: JSON.stringify({ API_HOST: "https://synthetic.example", PORT: "8080" }),
  [composites.meta]: JSON.stringify({ name: "Synthetic Development", isSub: false }),
  [composites.inherits]: JSON.stringify({}),
  [composites.changesets]: JSON.stringify([
    { actions: [{ type: "IMPORT_ENVIRONMENT" }], message: "synthetic commit" },
  ]),
  [composites.override]: JSON.stringify({ API_HOST: "https://override.example" }),
};
const keyableParts: Record<string, string[]> = {
  // read + read_meta + read_history device
  deviceA: [composites.env, composites.meta, composites.changesets],
  // read + read_inherits device
  deviceB: [composites.env, composites.inherits],
  // generated keyable (server/local key): env only
  generatedEnvkey1: [composites.env, composites.override],
};

const wrapKeys = (
  keys: Record<string, string>,
  sender: string
): Record<string, Record<string, EncryptedData>> => {
  const wrapped: Record<string, Record<string, EncryptedData>> = {};
  for (const [keyable, parts] of Object.entries(keyableParts)) {
    wrapped[keyable] = {};
    for (const composite of parts) {
      wrapped[keyable][composite] = encrypt({
        data: keys[composite],
        pubkey: keypairs[keyable].pubkey,
        privkey: keypairs[sender].privkey,
      });
    }
  }
  return wrapped;
};

const buildEnvelope = (sender: string) => {
  const keys: Record<string, string> = {};
  const blobs: Record<string, EncryptedData> = {};
  for (const [composite, plaintext] of Object.entries(plaintexts)) {
    const key = symmetricEncryptionKey();
    keys[composite] = key;
    blobs[composite] = encryptSymmetricWithKey({
      data: plaintext,
      encryptionKey: key,
    });
  }
  return { keys, blobs, wrappedKeys: wrapKeys(keys, sender) };
};

const rotateParts = [composites.env, composites.changesets];
const initialEnvelope = buildEnvelope("senderDevice");
const rotatedKeys = { ...initialEnvelope.keys };
const rotatedBlobs = { ...initialEnvelope.blobs };
for (const composite of rotateParts) {
  const key = symmetricEncryptionKey();
  rotatedKeys[composite] = key;
  rotatedBlobs[composite] = encryptSymmetricWithKey({
    data: plaintexts[composite],
    encryptionKey: key,
  });
}
const rotatedEnvelope = {
  keys: rotatedKeys,
  blobs: rotatedBlobs,
  wrappedKeys: wrapKeys(rotatedKeys, "senderDevice"),
};

const envelopeFixtures = [
  {
    name: "config-envelope-rotate-env-and-changesets",
    sender: "senderDevice",
    keyables: keyableParts,
    plaintexts,
    initial: initialEnvelope,
    rotated: { parts: rotateParts, envelope: rotatedEnvelope },
  },
];

// ---------------------------------------------------------------------------

// Generator self-check: every ciphertext above must decrypt with the oracle
// before it is written, so a bad fixture never reaches the Go tests.
for (const f of boxFixtures) {
  const opened = decrypt({
    encrypted: f.encrypted,
    pubkey: keypairs[f.sender].pubkey,
    privkey: keypairs[f.recipient].privkey,
  });
  if (opened !== f.plaintext) {
    throw new Error(`box fixture ${f.name} did not round-trip`);
  }
}
for (const f of symmetricFixtures) {
  const opened = decryptSymmetricWithKey({
    encrypted: f.encrypted,
    encryptionKey: f.key,
  });
  if (opened !== f.plaintext) {
    throw new Error(`symmetric fixture ${f.name} did not round-trip`);
  }
}
for (const f of passphraseFixtures) {
  const opened = decryptSymmetricWithPassphrase({
    encrypted: f.encrypted,
    passphrase: f.passphrase,
  });
  if (opened !== f.plaintext) {
    throw new Error(`passphrase fixture ${f.name} did not round-trip`);
  }
}
for (const [keyable, parts] of Object.entries(keyableParts)) {
  for (const composite of parts) {
    const key = decrypt({
      encrypted: initialEnvelope.wrappedKeys[keyable][composite],
      pubkey: keypairs["senderDevice"].pubkey,
      privkey: keypairs[keyable].privkey,
    });
    if (key !== initialEnvelope.keys[composite]) {
      throw new Error(`envelope wrap ${keyable}/${composite} did not round-trip`);
    }
    if (
      decryptSymmetricWithKey({
        encrypted: initialEnvelope.blobs[composite],
        encryptionKey: key,
      }) !== plaintexts[composite]
    ) {
      throw new Error(`envelope blob ${composite} did not round-trip`);
    }
  }
}

const fixture = {
  description:
    "TS -> Go crypto interop fixtures generated from @core/lib/crypto/inline. Synthetic data only.",
  generator: "scripts/parity/gen_crypto_fixtures.sh",
  deterministic: ["keypairs", "kdf[].derivedKey", "plaintexts"],
  nonceRandom: [
    "box[].encrypted",
    "symmetric[].encrypted",
    "passphrase[].encrypted",
    "envelopes[].initial/rotated",
  ],
  keypairs,
  box: boxFixtures,
  symmetric: symmetricFixtures,
  kdf: kdfVectors,
  passphrase: passphraseFixtures,
  signed: signedFixtures,
  envelopes: envelopeFixtures,
};

const outDir = path.resolve(
  __dirname,
  "../../public/sdks/envkey-source/crypto/testdata"
);
fs.mkdirSync(outDir, { recursive: true });
const outPath = path.join(outDir, "ts_to_go.json");
fs.writeFileSync(outPath, JSON.stringify(fixture, null, 2) + "\n");
console.log(`wrote ${outPath}`);
