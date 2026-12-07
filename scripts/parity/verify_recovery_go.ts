/**
 * Verifies a Go-generated recovery-key fixture with the real TS crypto
 * (@core/lib/crypto/inline + @core/lib/crypto/utils). Exit 0 means the Go
 * recovery API's output is accepted by the TS oracle.
 *
 * Usage: scripts/parity/verify_recovery_go.sh [fixture.json]
 *   default: /tmp/... fixture emitted by TestWriteGoRecoveryFixture
 *
 * Checks (all real TS functions, no reimplementation):
 *   - identityHash = sha256(JSON.stringify({hostUrl, encryptionKey}))
 *   - decryptPrivateKey opens the Go secretbox with the Go phrase
 *   - the decrypted privkey matches the emitted privkey
 *   - the recovery pubkey verifies against the captured device signer
 *   - verifyJson opens the Go-signed trusted root with the recovery pubkey
 *     and the message is the expected RootTrustChain
 */
import * as fs from "fs";
import { box, sign } from "tweetnacl";

import {
  decryptPrivateKey,
  verifyJson,
  verifyPublicKeySignature,
} from "../../public/app/core/src/lib/crypto/inline";
import { sha256 } from "../../public/app/core/src/lib/crypto/utils";

const fixturePath = process.argv[2];
if (!fixturePath) {
  console.error("usage: verify_recovery_go.ts <fixture.json>");
  process.exit(2);
}

const assert = (condition: unknown, message: string) => {
  if (!condition) throw new Error(`GO->TS RECOVERY FAIL: ${message}`);
};
const b64 = (buf: Uint8Array) => Buffer.from(buf).toString("base64");
const json = JSON.parse(fs.readFileSync(fixturePath, "utf8"));

const phrase: string = json.encryptionKey;
const phraseWords = phrase.split(" ");
assert(phraseWords.length === 12, `phrase must have 12 words, got ${phraseWords.length}`);
assert(
  new Set(phraseWords).size === 12,
  "phrase words must be unique"
);
assert(
  phraseWords.every((word: string) => /^[a-z]+$/.test(word)),
  "phrase words must use the TS wordlist alphabet"
);

const identityHash = sha256(
  JSON.stringify({ hostUrl: json.hostUrl, encryptionKey: phrase })
);
assert(
  identityHash === json.identityHash,
  "identityHash does not match sha256(JSON.stringify({hostUrl, encryptionKey}))"
);

const decrypted = decryptPrivateKey({
  encryptedPrivkey: json.encryptedPrivkey,
  encryptionKey: phrase,
});
assert(decrypted !== null, "TS could not decrypt the Go recovery privkey");
assert(
  JSON.stringify(decrypted) === JSON.stringify(json.privkey),
  "TS decrypted a different privkey than Go emitted"
);

const derivedSigningPubkey = b64(
  sign.keyPair.fromSecretKey(
    Buffer.from(json.privkey.keys.signingKey, "base64")
  ).publicKey
);
const derivedBoxPubkey = b64(
  box.keyPair.fromSecretKey(
    Buffer.from(json.privkey.keys.encryptionKey, "base64")
  ).publicKey
);
assert(
  derivedSigningPubkey === json.pubkey.keys.signingKey &&
    derivedBoxPubkey === json.pubkey.keys.encryptionKey,
  "Go recovery privkey does not derive the Go recovery pubkey"
);

assert(
  verifyPublicKeySignature({
    signedPubkey: json.pubkey,
    signerPubkey: json.signerPubkey,
  }),
  "TS rejected the device signature on the Go recovery pubkey"
);

const verifiedRoot = verifyJson({
  signed: json.signedTrustedRoot.data,
  pubkey: json.pubkey,
});
assert(verifiedRoot !== null, "TS could not verify the Go-signed trusted root");
assert(
  JSON.stringify(verifiedRoot) === json.expectedChainMessage,
  "Go-signed trusted root message differs from the expected chain"
);

console.log(
  `GO->TS RECOVERY OK: phrase=12 words, identityHash=${identityHash.slice(0, 12)}..., ` +
    `privkey=decrypted, pubkey=device-signed, root=verified`
);
