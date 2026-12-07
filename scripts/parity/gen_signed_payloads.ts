/**
 * Turns the raw signed-payload recording into the committed Go fixture.
 *
 * Inputs (all produced by record_signed_payloads.sh):
 *   .state/signed_payloads/requests.log  nginx JSON access log ($request_body)
 *   .state/signed_payloads/_signed_raw/  CLI stdout/stderr/argv + core auth
 *
 * The captured API body carries the TS signature. Because NaCl ed25519 `sign`
 * is deterministic, byte equality of the signed `data` field is only possible
 * when the pre-signing JSON bytes match exactly. The fixture therefore stores:
 *   - the captured action bodies (meta removed: auth token/session/timestamps),
 *   - the decoded signed message (the exact TS JSON bytes the signature covers),
 *   - the ordered chain entries + the signer privkey, so Go can rebuild it.
 *
 * The GENERATE_KEY body from `servers create` carries both signed classes:
 *   - payload.signedTrustedRoot     (access grant, generated-key signer)
 *   - payload.encryptedByTrustChain (config-update key set, device signer;
 *                                    the same signJson call as UPDATE_ENVS)
 * The pending-only UPDATE_ENVS envelope is captured too, with its observed
 * "no encryptedByTrustChain" property (TS 2.5.0 reuses existing env keys for
 * pending commits, so no keyable parents are wrapped).
 *
 * It also emits pure TS `signJson` vectors (real @core crypto) for ordering and
 * HTML-escaping hazards, which the scripted CLI flow does not naturally
 * produce (single-entry chains, no `<`/`>`/`&` chars).
 *
 * Run: scripts/parity/record_signed_payloads.sh
 */
import * as fs from "fs";
import * as path from "path";
import { sign } from "tweetnacl";
import { encodeBase64 } from "tweetnacl-util";

import {
  decryptSymmetricWithKey,
  signJson,
} from "../../public/app/core/src/lib/crypto/inline";

type Keypair = { pubkey: any; privkey: any };

const seededSignKeypair = (seedB64: string): Keypair => {
  const { publicKey, secretKey } = sign.keyPair.fromSeed(
    Buffer.from(seedB64, "base64")
  );
  return {
    pubkey: {
      keys: { signingKey: encodeBase64(publicKey), encryptionKey: "" },
    },
    privkey: {
      keys: { signingKey: encodeBase64(secretKey), encryptionKey: "" },
    },
  };
};

const b64ToBuf = (s: string) => Buffer.from(s, "base64");

const decodeSignedData = (data: string) => {
  const buf = b64ToBuf(data);
  return {
    signature: buf.subarray(0, 64),
    message: buf.subarray(64).toString("utf8"),
  };
};

const verifySignedData = (data: string, signingPubkeyKey: string) => {
  const signed = sign.open(b64ToBuf(data), b64ToBuf(signingPubkeyKey));
  if (!signed) throw new Error("captured signature does not verify");
  return Buffer.from(signed).toString("utf8");
};

const readJson = (p: string) => JSON.parse(fs.readFileSync(p, "utf8"));

const rawDir = process.argv[2];
const logPath = process.argv[3];
const outPath = process.argv[4];
if (!rawDir || !logPath || !outPath) {
  console.error("usage: gen_signed_payloads.ts <raw-dir> <requests.log> <out.json>");
  process.exit(2);
}

// --- captured request bodies -------------------------------------------------
const logLines = fs
  .readFileSync(logPath, "utf8")
  .split("\n")
  .filter((line) => line.trim() !== "")
  .map((line) => JSON.parse(line));

const bodies: any[] = logLines
  .filter((line) => line.m === "POST" && line.u.startsWith("/action") && line.b)
  .map((line) => JSON.parse(line.b));

const actionBodies = (type: string) =>
  bodies.filter(
    (body) => body.type === type || body.type === `envkey/api/${type}`
  );

const takeAction = (type: string) => {
  const found = actionBodies(type);
  if (found.length !== 1) {
    throw new Error(
      `expected exactly 1 ${type} request, recorded ${found.length}: ${found
        .map((b) => b.type)
        .join(",")}`
    );
  }
  return found[0];
};

const coreAuth = readJson(path.join(rawDir, "core-auth.json"));
const accountId = coreAuth.accountId;
const accountAuth = coreAuth.orgUserAccounts[accountId];
if (!accountAuth || !accountAuth.privkey) {
  throw new Error("core auth has no privkey for the sandbox account");
}

const normalizeBody = (body: any) => {
  const normalized = { ...body };
  delete normalized.meta;
  return normalized;
};

const entriesOf = (message: string) =>
  Object.entries(JSON.parse(message)).map(([pubkeyId, trusted]) => ({
    pubkeyId,
    trusted,
  }));

// --- GENERATE_KEY: access-grant signed payload ----------------------
const generateKeyBody = takeAction("GENERATE_KEY");
const generateKeySigned = generateKeyBody.payload.signedTrustedRoot.data as string;
const generateKeyMessage = verifySignedData(
  generateKeySigned,
  generateKeyBody.payload.pubkey.keys.signingKey
);
if (generateKeyMessage !== decodeSignedData(generateKeySigned).message) {
  throw new Error("GENERATE_KEY message mismatch");
}

// The signed payload's producer is the generated envkey keypair. Its privkey
// is only available encrypted; the CLI prints the full ENVKEY (id part +
// encryption key) on stdout, so recover the encryption key from there.
const generateKeyStdout = fs.readFileSync(
  path.join(rawDir, "02-servers-create", "stdout.txt"),
  "utf8"
);
const envkeyIdPart = generateKeyBody.payload.envkeyIdPart as string;
const envkeyMatch = generateKeyStdout.match(
  new RegExp(envkeyIdPart + "-([A-Za-z0-9]{22})")
);
if (!envkeyMatch) {
  throw new Error(
    `could not find printed ENVKEY for ${envkeyIdPart} in servers create stdout`
  );
}
const generatedPrivkey = (() => {
  const decrypted = decryptSymmetricWithKey({
    encrypted: generateKeyBody.payload.encryptedPrivkey,
    encryptionKey: envkeyMatch[1],
  });
  if (!decrypted) throw new Error("could not decrypt generated privkey");
  return JSON.parse(decrypted);
})();
const generatedPubkey = generateKeyBody.payload.pubkey;
const derivedGeneratedPubkey = encodeBase64(
  sign.keyPair.fromSecretKey(b64ToBuf(generatedPrivkey.keys.signingKey))
    .publicKey
);
if (derivedGeneratedPubkey !== generatedPubkey.keys.signingKey) {
  throw new Error("generated privkey does not match the captured pubkey");
}

// --- UPDATE_ENVS: config-update signed payload --------------------------------
const updateEnvsBodies = actionBodies("UPDATE_ENVS");
const updateEnvsBody = updateEnvsBodies.find(
  (body) => body.payload.encryptedByTrustChain
);
if (!updateEnvsBody) {
  throw new Error(
    `UPDATE_ENVS has no encryptedByTrustChain (recorded ${updateEnvsBodies.length} bodies)`
  );
}
const updateEnvsSigned = updateEnvsBody.payload.encryptedByTrustChain.data;
const deviceSigningPubkey = encodeBase64(
  sign.keyPair.fromSecretKey(b64ToBuf(accountAuth.privkey.keys.signingKey))
    .publicKey
);
const updateEnvsMessage = verifySignedData(updateEnvsSigned, deviceSigningPubkey);

const captures = [
  {
    name: "generate-key-access-grant",
    signedClass: "access-grant",
    description:
      "GENERATE_KEY for `servers create`: signedTrustedRoot is the org's " +
      "RootTrustChain signed by the generated server-envkey privkey.",
    actionType: "GENERATE_KEY",
    signedField: "payload.signedTrustedRoot.data",
    requestBody: normalizeBody(generateKeyBody),
    inputs: {
      chainKind: "root",
      entries: entriesOf(generateKeyMessage),
      signerPubkey: generatedPubkey,
      signerPrivkey: generatedPrivkey,
    },
    expectedMessage: generateKeyMessage,
    expectedData: generateKeySigned,
  },
  {
    name: "update-envs-config-update",
    signedClass: "config-update",
    description:
      "UPDATE_ENVS for a commit that regenerates a branch env key: " +
      "encryptedByTrustChain is the device's UserTrustChain signed by the " +
      "sandbox device privkey. The key set wraps the branch's server keyable.",
    actionType: "UPDATE_ENVS",
    signedField: "payload.encryptedByTrustChain.data",
    requestBody: normalizeBody(updateEnvsBody),
    inputs: {
      chainKind: "user",
      entries: entriesOf(updateEnvsMessage),
      signerPubkey: {
        keys: { signingKey: deviceSigningPubkey, encryptionKey: "" },
      },
      signerPrivkey: accountAuth.privkey,
    },
    expectedMessage: updateEnvsMessage,
    expectedData: updateEnvsSigned,
  },
];

// --- pure TS signJson vectors (order + HTML escaping) ------------------------
const vectorSigner = seededSignKeypair("OcjCTlVfnetHQ5ciFCfyrJhsd7NLKE8/Bs53erPMz8Q=");
const vectorPubkeyA = {
  keys: {
    signingKey: "synthetic-signing-key-A",
    encryptionKey: "synthetic-encryption-key-A",
  },
};
const vectorPubkeyB = {
  keys: {
    signingKey: "synthetic-signing-key-B",
    encryptionKey: "synthetic-encryption-key-B",
  },
};

// Insertion order is deliberately NOT lexicographic: JSON.stringify preserves
// the object's insertion order, Go maps would sort these keys.
const orderedChain = {
  "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz": [
    "cliUser",
    vectorPubkeyA,
    "signed-by-id-1",
  ],
  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa": [
    "root",
    vectorPubkeyB,
  ],
};
const orderedSigned = signJson({ data: orderedChain, privkey: vectorSigner.privkey });

const htmlChain = {
  "1111111111111111111111111111111111111111111111111111111111111111": [
    "cliUser",
    vectorPubkeyA,
    "a&b<c>d",
  ],
};
const htmlSigned = signJson({ data: htmlChain, privkey: vectorSigner.privkey });

const vectors = [
  {
    name: "ts-signjson-ordered-chain",
    description:
      "Two-entry chain in non-lexicographic insertion order; Go must preserve " +
      "fixture entry order, not sort keys.",
    entries: entriesOf(JSON.stringify(orderedChain)),
    signerPubkey: vectorSigner.pubkey,
    signerPrivkey: vectorSigner.privkey,
    expectedMessage: JSON.stringify(orderedChain),
    expectedData: orderedSigned,
  },
  {
    name: "ts-signjson-html-chars",
    description:
      "Value containing &, <, >: TS JSON.stringify emits them raw; Go must " +
      "sign with SetEscapeHTML(false).",
    entries: entriesOf(JSON.stringify(htmlChain)),
    signerPubkey: vectorSigner.pubkey,
    signerPrivkey: vectorSigner.privkey,
    expectedMessage: JSON.stringify(htmlChain),
    expectedData: htmlSigned,
  },
];

const fixture = {
  description:
    "Captured TS CLI 2.5.0 API bodies for the signed-payload classes, plus " +
    "pure TS signJson vectors. Synthetic seeded data only; meta (auth " +
    "token/session/timestamps) removed. Generated by " +
    "scripts/parity/record_signed_payloads.sh.",
  generator: "scripts/parity/record_signed_payloads.sh",
  normalization:
    "requestBody = captured action minus meta (auth token, client/session " +
    "metadata, graphUpdatedAt). payload (including the signed data) is exactly " +
    "as sent. Signatures are deterministic; reruns produce fresh key material.",
  recordingFlow: {
    steps: [
      "accounts accept-invite --invite-token <seed> --encryption-token <seed> --name parity-device",
      "branch create parity-app development signed-branch",
      "servers create parity-app development parity-signed-server --branch signed-branch",
      "envs set parity-app development PARITY_SIGNED_KEY=parity-signed-value --branch signed-branch",
      "envs commit parity-app signed-branch --json",
    ],
    syntheticDbMutation:
      "between the server and env stages the branch environment's " +
      "'env|<app>|<branch>|env|env' key rows are deleted from the disposable " +
      "seed snapshot DB and the core cache is cleared, so the commit must " +
      "regenerate the env key and wrap it for the branch's server keyable " +
      "(the TS UPDATE_ENVS signed-payload path). setup.sh restores the " +
      "snapshot; the parity corpus is never touched.",
  },
  captures,
  vectors,
};

fs.writeFileSync(outPath, JSON.stringify(fixture, null, 2) + "\n");
console.log(
  `wrote ${outPath}: ${captures.length} signed captures, ${vectors.length} vectors`
);
