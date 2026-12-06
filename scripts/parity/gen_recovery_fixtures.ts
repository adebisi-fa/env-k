/**
 * Turns a real TS recovery-key capture into the committed Go fixtures:
 *   public/sdks/envkey-source/crypto/testdata/recovery.json
 *   public/sdks/envkey-source/crypto/testdata/trust_chains.json
 *
 * Inputs (produced by scripts/parity/record_recovery.sh):
 *   <raw-dir>/00-accept-invite/stdout.txt   CLI recovery phrase
 *   <raw-dir>/core-auth.json                sandbox device auth (privkey)
 *   <requests.log>                          nginx $request_body capture
 *   <seed.json>                             synthetic host URL
 *
 * All values are synthetic local-parity data. The recovery phrase, keypairs
 * and ciphertexts are disposable sandbox artifacts, captured so the Go port
 * can prove it decrypts/verifies real TS output.
 *
 * Run: scripts/parity/record_recovery.sh
 */
import * as fs from "fs";
import * as path from "path";
import { createHash } from "crypto";
import { box, sign } from "tweetnacl";
import { encodeBase64 } from "tweetnacl-util";
import { codec, hash } from "sjcl";

import {
  decryptPrivateKey,
  encryptPrivateKey,
  signJson,
  signPublicKey,
  verifyJson,
  verifyPublicKeySignature,
} from "../../public/app/core/src/lib/crypto/inline";
import { sha256 } from "../../public/app/core/src/lib/crypto/utils";

const readJson = (p: string) => JSON.parse(fs.readFileSync(p, "utf8"));
const b64 = (buf: Uint8Array) => Buffer.from(buf).toString("base64");
const sha256Hex = (s: string) => createHash("sha256").update(s, "utf8").digest("hex");

const rawDir = process.argv[2];
const logPath = process.argv[3];
const seedPath = process.argv[4];
const outDir = process.argv[5];
if (!rawDir || !logPath || !seedPath || !outDir) {
  console.error(
    "usage: gen_recovery_fixtures.ts <raw-dir> <requests.log> <seed.json> <out-dir>"
  );
  process.exit(2);
}

const seed = readJson(seedPath);
const coreAuth = readJson(path.join(rawDir, "core-auth.json"));
const accountAuth = coreAuth.orgUserAccounts[coreAuth.accountId];
if (!accountAuth || !accountAuth.privkey) {
  throw new Error("core auth has no privkey for the sandbox account");
}
const hostUrl = accountAuth.hostUrl || seed.hostUrl;

// --- wordlist checksum (same canonical form as the Go package) --------------
const phraseSource = fs.readFileSync(
  path.resolve(__dirname, "../../public/app/core/src/lib/crypto/phrase.ts"),
  "utf8"
);
const wordBlock = phraseSource.split("const words = [")[1] ?? "";
const wordBlockBody = wordBlock.split("];", 1)[0];
const words: string[] = [];
for (const line of wordBlockBody.split("\n")) {
  const match = line.match(/^\s*"([a-z]+)",\s*$/);
  if (match) words.push(match[1]);
}
if (words.length !== 1952 || new Set(words).size !== 1952) {
  throw new Error(`unexpected TS wordlist shape: ${words.length} words`);
}
const wordlistSha256 = sha256Hex(words.join("\n"));

// --- recovery phrase from the captured CLI stdout ---------------------------
const acceptOut = fs.readFileSync(
  path.join(rawDir, "00-accept-invite", "stdout.txt"),
  "utf8"
);
const phraseMatches: string[] = [];
for (const line of acceptOut.split("\n")) {
  const match = line.match(/^([a-z]+(?: [a-z]+){11})$/);
  if (match) phraseMatches.push(match[1]);
}
if (phraseMatches.length !== 1) {
  throw new Error(
    `expected exactly one recovery phrase in accept-invite stdout, got ${phraseMatches.length}`
  );
}
const phrase = phraseMatches[0];
const phraseWords = phrase.split(" ");
if (
  phraseWords.length !== 12 ||
  new Set(phraseWords).size !== 12 ||
  phraseWords.some((w) => !words.includes(w))
) {
  throw new Error("captured recovery phrase is not a valid TS phrase");
}

// --- captured CREATE_RECOVERY_KEY body --------------------------------------
const logLines = fs
  .readFileSync(logPath, "utf8")
  .split("\n")
  .filter((line) => line.trim() !== "")
  .map((line) => JSON.parse(line));
const bodies = logLines
  .filter((line) => line.m === "POST" && line.u.startsWith("/action") && line.b)
  .map((line) => JSON.parse(line.b));
const createBodies = bodies.filter(
  (body) =>
    body.type === "CREATE_RECOVERY_KEY" ||
    body.type === "envkey/api/CREATE_RECOVERY_KEY"
);
if (createBodies.length !== 1) {
  throw new Error(
    `expected exactly 1 CREATE_RECOVERY_KEY request, got ${createBodies.length}`
  );
}
const body = createBodies[0];
const recoveryKey = body.payload.recoveryKey;
const signedTrustedRoot = body.payload.signedTrustedRoot;
if (!recoveryKey || !signedTrustedRoot) {
  throw new Error("CREATE_RECOVERY_KEY body lacks recoveryKey/signedTrustedRoot");
}

// --- device signer identity (the sandbox device that approved the key) ------
const deviceSigningKeypair = sign.keyPair.fromSecretKey(
  Buffer.from(accountAuth.privkey.keys.signingKey, "base64")
);
const deviceBoxKeypair = box.keyPair.fromSecretKey(
  Buffer.from(accountAuth.privkey.keys.encryptionKey, "base64")
);
const devicePubkey = {
  keys: {
    signingKey: b64(deviceSigningKeypair.publicKey),
    encryptionKey: b64(deviceBoxKeypair.publicKey),
  },
};
const devicePubkeyId = sha256(JSON.stringify(devicePubkey));
if (!verifyPublicKeySignature({ signedPubkey: recoveryKey.pubkey, signerPubkey: devicePubkey })) {
  throw new Error("captured recovery pubkey is not signed by the sandbox device");
}

// --- recovery key decryption + verification (the TS oracle's own checks) ----
const identityHash = sha256(JSON.stringify({ hostUrl, encryptionKey: phrase }));
if (identityHash !== recoveryKey.identityHash) {
  throw new Error("captured identityHash does not match the captured phrase");
}
const recoveryPrivkey = decryptPrivateKey({
  encryptedPrivkey: recoveryKey.encryptedPrivkey,
  encryptionKey: phrase,
});
if (!recoveryPrivkey) throw new Error("could not decrypt captured recovery privkey");
const derivedSigningPubkey = b64(
  sign.keyPair.fromSecretKey(
    Buffer.from(recoveryPrivkey.keys.signingKey, "base64")
  ).publicKey
);
const derivedBoxPubkey = b64(
  box.keyPair.fromSecretKey(
    Buffer.from(recoveryPrivkey.keys.encryptionKey, "base64")
  ).publicKey
);
if (
  derivedSigningPubkey !== recoveryKey.pubkey.keys.signingKey ||
  derivedBoxPubkey !== recoveryKey.pubkey.keys.encryptionKey
) {
  throw new Error("captured recovery privkey does not match the captured pubkey");
}

const trustedRootMessage = (() => {
  const verified = verifyJson({
    signed: signedTrustedRoot.data,
    pubkey: recoveryKey.pubkey,
  }) as Record<string, any>;
  return JSON.stringify(verified);
})();
const trustedRootVerified = JSON.parse(trustedRootMessage) as Record<string, any>;
const rootEntries = Object.entries(trustedRootVerified);
if (
  rootEntries.length === 0 ||
  rootEntries.some(([, trusted]) => (trusted as any[])[0] !== "root")
) {
  throw new Error("captured signed trusted root is not a root-only chain");
}

// --- phrase vector: known phrase -> TS-derived key + TS ciphertext ----------
const knownPhrase =
  "ability able aboard about above accept accident according account accurate acres across";
const knownPhraseDerivedKey = codec.base64.fromBits(hash.sha256.hash(knownPhrase));
if (
  knownPhraseDerivedKey !==
  Buffer.from(
    createHash("sha256").update(knownPhrase, "utf8").digest()
  ).toString("base64")
) {
  throw new Error("sjcl sha256(phrase) differs from node sha256(phrase)");
}
const vectorPrivkey = (() => {
  const signingSeed = createHash("sha256")
    .update("envk-recovery-vector-signing", "utf8")
    .digest();
  const boxSeed = createHash("sha256")
    .update("envk-recovery-vector-box", "utf8")
    .digest();
  const signing = sign.keyPair.fromSeed(signingSeed);
  const encryption = box.keyPair.fromSecretKey(boxSeed);
  return {
    keys: {
      signingKey: b64(signing.secretKey),
      encryptionKey: b64(encryption.secretKey),
    },
  };
})();
const vectorEncryptedPrivkey = encryptPrivateKey({
  privkey: vectorPrivkey,
  encryptionKey: knownPhrase,
});
const vectorDecrypted = decryptPrivateKey({
  encryptedPrivkey: vectorEncryptedPrivkey,
  encryptionKey: knownPhrase,
});
if (JSON.stringify(vectorDecrypted) !== JSON.stringify(vectorPrivkey)) {
  throw new Error("TS known-phrase vector does not round-trip");
}

// --- trust chains: multi-hop root replacement ------------------------------
// The captured root chain (verified above) is a real TS artifact signed by the
// captured recovery key. The replacement variants use fresh synthetic keys so
// the whole chain is constructible: old root R -> intermediate M -> new root N,
// every pubkey signed by the previous link with the real TS signer.
const seededKeys = (label: string) => {
  const signingSeed = createHash("sha256")
    .update(`envk-recovery-${label}-signing`, "utf8")
    .digest();
  const boxSeed = createHash("sha256")
    .update(`envk-recovery-${label}-box`, "utf8")
    .digest();
  const signing = sign.keyPair.fromSeed(signingSeed);
  const encryption = box.keyPair.fromSecretKey(boxSeed);
  return {
    pubkey: {
      keys: {
        signingKey: b64(signing.publicKey),
        encryptionKey: b64(encryption.publicKey),
      },
    },
    privkey: {
      keys: {
        signingKey: b64(signing.secretKey),
        encryptionKey: b64(encryption.secretKey),
      },
    },
  };
};

const oldRoot = seededKeys("trust-old-root");
const intermediate = seededKeys("trust-intermediate");
const newRoot = seededKeys("trust-new-root");
const unknownKey = seededKeys("unknown-signer");

const signedOldRoot = signPublicKey({
  privkey: oldRoot.privkey,
  pubkey: oldRoot.pubkey,
});
const signedIntermediate = signPublicKey({
  privkey: oldRoot.privkey,
  pubkey: intermediate.pubkey,
});
const signedNewRoot = signPublicKey({
  privkey: intermediate.privkey,
  pubkey: newRoot.pubkey,
});

const oldRootId = sha256(JSON.stringify(signedOldRoot));
const intermediateId = sha256(JSON.stringify(signedIntermediate));
const newRootId = sha256(JSON.stringify(signedNewRoot));
const unknownSignerId = sha256(JSON.stringify(unknownKey.pubkey));

const replacementTrustedRoot = {
  [oldRootId]: ["root", signedOldRoot],
};
const replacementChain = {
  [newRootId]: ["recoveryKey", signedNewRoot, intermediateId],
  [intermediateId]: ["recoveryKey", signedIntermediate, oldRootId],
};
const replacementChainEntries = Object.entries(replacementChain).map(
  ([pubkeyId, trusted]) => ({ pubkeyId, trusted })
);
const validSignedChain = signJson({
  data: replacementChain,
  privkey: newRoot.privkey,
});

if (
  !verifyPublicKeySignature({
    signedPubkey: signedIntermediate,
    signerPubkey: oldRoot.pubkey,
  }) ||
  !verifyPublicKeySignature({
    signedPubkey: signedNewRoot,
    signerPubkey: intermediate.pubkey,
  }) ||
  JSON.stringify(
    verifyJson({ signed: validSignedChain, pubkey: newRoot.pubkey })
  ) !== JSON.stringify(replacementChain)
) {
  throw new Error("TS replacement fixture does not verify with the TS oracle");
}

const reorderedMessage = (() => {
  const reversed: Record<string, any> = {};
  for (const [id, trusted] of replacementChainEntries
    .map((entry) => [entry.pubkeyId, entry.trusted] as [string, any])
    .reverse()) {
    reversed[id] = trusted;
  }
  return JSON.stringify(reversed);
})();

const replacementCases = [
  {
    name: "valid-replacement",
    expect: "accept",
    description:
      "New root N (signed by intermediate M) whose trust chain walks " +
      "N -> M -> old root R.",
    trustedRoot: replacementTrustedRoot,
    replacingPubkey: signedNewRoot,
    signedReplacingTrustChain: { data: validSignedChain },
    message: JSON.stringify(replacementChain),
    entries: replacementChainEntries,
  },
  {
    name: "wrong-signer",
    expect: "reject",
    description: "Valid chain signed by R (old root) instead of the replacing key N.",
    trustedRoot: replacementTrustedRoot,
    replacingPubkey: signedNewRoot,
    signedReplacingTrustChain: {
      data: signJson({
        data: replacementChain,
        privkey: oldRoot.privkey,
      }),
    },
    message: JSON.stringify(replacementChain),
    entries: replacementChainEntries,
  },
  {
    name: "broken-chain-missing-intermediate",
    expect: "reject",
    description:
      "Chain skips M; N's signer is not in the trusted root or chain.",
    trustedRoot: replacementTrustedRoot,
    replacingPubkey: signedNewRoot,
    signedReplacingTrustChain: {
      data: signJson({
        data: {
          [newRootId]: ["recoveryKey", signedNewRoot, intermediateId],
        },
        privkey: newRoot.privkey,
      }),
    },
    message: JSON.stringify({
      [newRootId]: ["recoveryKey", signedNewRoot, intermediateId],
    }),
  },
  {
    name: "unknown-signer",
    expect: "reject",
    description:
      "Chain entry points N at a signing key that exists nowhere (correctly " +
      "signed, so only the walk can reject it).",
    trustedRoot: replacementTrustedRoot,
    replacingPubkey: signedNewRoot,
    signedReplacingTrustChain: {
      data: signJson({
        data: {
          [newRootId]: ["recoveryKey", signedNewRoot, unknownSignerId],
        },
        privkey: newRoot.privkey,
      }),
    },
    message: JSON.stringify({
      [newRootId]: ["recoveryKey", signedNewRoot, unknownSignerId],
    }),
  },
  {
    name: "unsigned-replacing-pubkey",
    expect: "reject",
    description:
      "Replacing pubkey missing M's signature; the correctly-signed chain " +
      "still cannot vouch for it.",
    trustedRoot: replacementTrustedRoot,
    replacingPubkey: newRoot.pubkey,
    signedReplacingTrustChain: { data: validSignedChain },
    message: JSON.stringify(replacementChain),
  },
  {
    name: "tampered-signature",
    expect: "reject",
    description: "One signature byte flipped in the valid replacement.",
    trustedRoot: replacementTrustedRoot,
    replacingPubkey: signedNewRoot,
    signedReplacingTrustChain: {
      data: (() => {
        const buf = Buffer.from(validSignedChain, "base64");
        buf[0] ^= 0xff;
        return buf.toString("base64");
      })(),
    },
    message: JSON.stringify(replacementChain),
  },
  {
    name: "order-mutated-json",
    expect: "reject",
    description:
      "The same two chain entries in reversed object order, keeping the " +
      "original signature: JSON bytes are the signed contract.",
    trustedRoot: replacementTrustedRoot,
    replacingPubkey: signedNewRoot,
    signedReplacingTrustChain: {
      data: (() => {
        const signed = Buffer.from(validSignedChain, "base64");
        return Buffer.concat([
          signed.subarray(0, 64),
          Buffer.from(reorderedMessage, "utf8"),
        ]).toString("base64");
      })(),
    },
    message: reorderedMessage,
  },
  {
    name: "malformed-entry-shape",
    expect: "reject",
    description:
      "Correctly signed chain whose recoveryKey tuple has 2 elements instead " +
      "of 3: signature is valid, the wire shape is not.",
    trustedRoot: replacementTrustedRoot,
    replacingPubkey: signedNewRoot,
    signedReplacingTrustChain: {
      data: signJson({
        data: { [newRootId]: ["recoveryKey", signedNewRoot] },
        privkey: newRoot.privkey,
      }),
    },
    message: JSON.stringify({ [newRootId]: ["recoveryKey", signedNewRoot] }),
  },
];

// A cyclic chain is Go-only: TS's loop never records visited ids, so the
// oracle would not terminate. Cross-sign two fresh keys so every signature in
// the cycle is genuinely valid and only the termination guard can reject it.
const cycleA = seededKeys("trust-cycle-a");
const cycleB = seededKeys("trust-cycle-b");
const signedCycleA = signPublicKey({
  privkey: cycleB.privkey,
  pubkey: cycleA.pubkey,
});
const signedCycleB = signPublicKey({
  privkey: cycleA.privkey,
  pubkey: cycleB.pubkey,
});
const cycleAId = sha256(JSON.stringify(signedCycleA));
const cycleBId = sha256(JSON.stringify(signedCycleB));
const cycleChain = {
  [cycleAId]: ["recoveryKey", signedCycleA, cycleBId],
  [cycleBId]: ["recoveryKey", signedCycleB, cycleAId],
};
const cyclicReplacement = {
  name: "cyclic-chain",
  expect: "reject",
  description: "Validly cross-signed cycle A -> B -> A. Go must terminate and reject.",
  trustedRoot: replacementTrustedRoot,
  replacingPubkey: signedCycleA,
  signedReplacingTrustChain: {
    data: signJson({ data: cycleChain, privkey: cycleA.privkey }),
  },
  message: JSON.stringify(cycleChain),
};

// --- emit fixtures -----------------------------------------------------------
const recoveryFixture = {
  description:
    "TS -> Go recovery-key fixture captured from a real TS CLI 2.5.0 " +
    "CREATE_RECOVERY_KEY request against the local parity API. Synthetic " +
    "sandbox key material only.",
  generator: "scripts/parity/record_recovery.sh",
  capture: {
    oracle: "public/app/client/core_process/src/handlers/recovery_keys.ts",
    action: "CREATE_RECOVERY_KEY via accounts accept-invite",
    phraseSource: "public/app/core/src/lib/crypto/phrase.ts",
    kdfSource: "public/app/core/src/lib/crypto/inline.ts encryptPrivateKey",
    hostUrl,
    org: accountAuth.orgName,
    email: accountAuth.email,
    deviceName: accountAuth.deviceName,
    requestType: body.type,
  },
  wordlistSha256,
  requestBody: (() => {
    const normalized = { ...body };
    delete normalized.meta;
    return normalized;
  })(),
  phrase: {
    value: phrase,
    wordCount: phraseWords.length,
    uniqueWords: new Set(phraseWords).size,
    derivedKey: codec.base64.fromBits(hash.sha256.hash(phrase)),
  },
  identityHash,
  recoveryKey: {
    identityHash: recoveryKey.identityHash,
    pubkey: recoveryKey.pubkey,
    encryptedPrivkey: recoveryKey.encryptedPrivkey,
  },
  recoveryPrivkey,
  deviceSignerPubkey: devicePubkey,
  deviceSignerPubkeyId: devicePubkeyId,
  deviceSignerPrivkey: accountAuth.privkey,
  signedTrustedRoot: { data: signedTrustedRoot.data },
  trustedRoot: {
    message: trustedRootMessage,
    entries: Object.entries(trustedRootVerified).map(([pubkeyId, trusted]) => ({
      pubkeyId,
      trusted,
    })),
  },
  phraseVectors: [
    {
      name: "ts-known-phrase",
      phrase: knownPhrase,
      derivedKey: knownPhraseDerivedKey,
      privkey: vectorPrivkey,
      encryptedPrivkey: vectorEncryptedPrivkey,
    },
  ],
};

const trustFixture = {
  description:
    "TS trust-chain fixtures: the captured root chain signed by the recovery " +
    "key, plus real-TS-signed root replacements (accept and reject variants). " +
    "Synthetic sandbox key material only.",
  generator: "scripts/parity/record_recovery.sh",
  identities: {
    // Captured: the recovery key and the sandbox device that signed it.
    recoveryKey: {
      id: sha256(JSON.stringify(recoveryKey.pubkey)),
      pubkey: recoveryKey.pubkey,
    },
    deviceSigner: { id: devicePubkeyId, pubkey: devicePubkey },
    // Synthetic replacement chain constructed with real TS signing.
    oldRoot: { id: oldRootId, pubkey: signedOldRoot },
    intermediate: { id: intermediateId, pubkey: signedIntermediate },
    newRoot: {
      id: newRootId,
      pubkey: signedNewRoot,
      privkey: newRoot.privkey,
    },
  },
  trustedRoot: {
    signed: { data: signedTrustedRoot.data },
    signerPubkey: recoveryKey.pubkey,
    message: trustedRootMessage,
    entries: Object.entries(trustedRootVerified).map(([pubkeyId, trusted]) => ({
      pubkeyId,
      trusted,
    })),
  },
  replacements: [...replacementCases, cyclicReplacement],
};

fs.mkdirSync(outDir, { recursive: true });
fs.writeFileSync(
  path.join(outDir, "recovery.json"),
  JSON.stringify(recoveryFixture, null, 2) + "\n"
);
fs.writeFileSync(
  path.join(outDir, "trust_chains.json"),
  JSON.stringify(trustFixture, null, 2) + "\n"
);
console.log(`wordlist sha256: ${wordlistSha256}`);
console.log(`recovery fixture: ${path.join(outDir, "recovery.json")}`);
console.log(`trust fixture: ${path.join(outDir, "trust_chains.json")}`);
