package trust

// Go port of the crypto/verification layer of the TS trust code (task 2.3).
// It is additive: the existing TrustedKeyablesChain API is untouched.
//
// TS oracle:
//
//	public/app/client/core_process/src/lib/trust/index.ts
//	  verifySignedTrustedRootPubkey() -> verifyJson(signedTrustedRoot, pubkey)
//	  verifyPubkeyWithTrustChain()    -> chain walk from a leaf to a root
//	  verifyRootPubkeyReplacement()   -> verify signedReplacingTrustChain with
//	                                     the replacing pubkey, then walk
//	public/app/core/src/types/trust.ts
//	  RootTrustChain = {[pubkeyHash]: ["root", pubkey]}
//	  UserTrustChain = {[pubkeyHash]: ["recoveryKey"|"cliUser"|"orgUserDevice", ...]}
//
// Trust is keyed by PubkeyHash, not by graph object id: a tuple's last tuple
// element is the pubkey hash of the signer, and each pubkey's detached
// signature covers JSON.stringify(pubkey.keys). The chain walk succeeds when
// it reaches a key present in the trusted root map; it fails on a missing
// entry, an invalid signature, or a cycle.
//
// Deliberate deviation: the TS loop declares a `checked` set but never adds to
// it, so a cyclic chain would loop forever. This port records visited ids and
// rejects cycles; valid chains behave identically.

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// RootPubkeyReplacement is the crypto-owned part of the TS
// Model.RootPubkeyReplacement: the new root's pubkey (signed by the previous
// chain) and the replacing trust chain signed by the new root's privkey.
type RootPubkeyReplacement struct {
	ReplacingPubkey           *crypto.Pubkey
	SignedReplacingTrustChain *crypto.SignedData
}

// VerifySignedTrustChain decodes and verifies a signed trust-chain object,
// returning the parsed chain. TS: verifyJson({signed, pubkey}).
func VerifySignedTrustChain(signed *crypto.SignedData, signer *crypto.Pubkey) (*crypto.TrustChain, error) {
	if signed == nil {
		return nil, errors.New("trust: signed trust chain is required")
	}
	if signer == nil {
		return nil, errors.New("trust: signer pubkey is required")
	}
	raw, err := base64.StdEncoding.DecodeString(signed.Data)
	if err != nil {
		return nil, fmt.Errorf("trust: signed trust chain is not base64: %w", err)
	}
	cleartext, err := crypto.VerifySignedCleartext(raw, signer)
	if err != nil {
		return nil, err
	}

	var chain crypto.TrustChain
	if err := json.Unmarshal(cleartext, &chain); err != nil {
		return nil, fmt.Errorf("trust: signed trust chain is malformed: %w", err)
	}
	return &chain, nil
}

// VerifyPubkeyWithTrustChain walks from verifyPubkey to a trusted root. It
// mirrors TS verifyPubkeyWithTrustChain(): at each step the current pubkey's
// signature is checked against its signer (directly, or through an invite
// pubkey for orgUserDevice entries), then the walk continues with the signer
// unless the signer itself is a trusted root.
//
// Fail-closed hardening (deliberate divergence from TS, see the report):
// TS trusts user-chain map keys as ids and accepts a "root" tuple inside a
// user chain, so a forged chain can invent a root. This port rejects both:
//   - a user-chain entry may not have type "root" (root tuples belong only to
//     the trusted root map);
//   - every chain id must equal sha256(JSON.stringify(entry pubkey));
//   - every trusted-root entry used as an anchor must be a "root" tuple whose
//     id is the hash of its pubkey.
//
// Valid TS-generated user chains never contain root tuples and always key
// entries by getPubkeyHash(), so this rejection is interop-safe.
func VerifyPubkeyWithTrustChain(verifyPubkey *crypto.Pubkey, trustedRoot, trustChain *crypto.TrustChain) error {
	if verifyPubkey == nil {
		return errors.New("trust: pubkey to verify is required")
	}
	if trustedRoot == nil {
		return errors.New("trust: trusted root chain is required")
	}
	if trustChain == nil {
		return errors.New("trust: user trust chain is required")
	}

	checked := make(map[string]struct{})
	currentPubkey := verifyPubkey
	currentID, err := crypto.PubkeyHash(currentPubkey)
	if err != nil {
		return err
	}

	for {
		if _, cycle := checked[currentID]; cycle {
			return errors.New("trust: circular trust chain")
		}
		checked[currentID] = struct{}{}

		if rootEntry, isRoot := trustedRoot.Lookup(currentID); isRoot {
			return verifyRootChainEntry(currentID, rootEntry)
		}

		trusted, ok := trustChain.Lookup(currentID)
		if !ok {
			return errors.New("trust: trusted pubkey chain broken")
		}
		if err := verifyUserChainEntry(currentID, trusted); err != nil {
			return err
		}

		var invitePubkey *crypto.Pubkey
		signerID := trusted.SignedByID
		if trusted.Type == "orgUserDevice" {
			invitePubkey = trusted.InvitePubkey
		}
		if signerID == "" {
			return errors.New("trust: trusted pubkey chain broken")
		}

		signer, ok := trustChain.Lookup(signerID)
		if ok {
			if err := verifyUserChainEntry(signerID, signer); err != nil {
				return err
			}
		} else {
			signer, ok = trustedRoot.Lookup(signerID)
			if !ok {
				return errors.New("trust: trusted pubkey chain broken")
			}
			if err := verifyRootChainEntry(signerID, signer); err != nil {
				return err
			}
		}

		if invitePubkey != nil {
			if err := crypto.VerifyPubkeySignature(currentPubkey, invitePubkey); err != nil {
				return err
			}
			if err := crypto.VerifyPubkeySignature(invitePubkey, signer.Pubkey); err != nil {
				return err
			}
		} else if err := crypto.VerifyPubkeySignature(currentPubkey, signer.Pubkey); err != nil {
			return err
		}

		if signer.Type == "root" {
			return nil
		}
		// TS continues with the signer's declared chain id (the map key), not a
		// freshly hashed pubkey id; TS-produced chains always coincide.
		currentPubkey = signer.Pubkey
		currentID = signerID
	}
}

// verifyUserChainEntry enforces the fail-closed user-chain invariants: no root
// tuples, a pubkey whose hash is the entry id, and an invite pubkey for
// orgUserDevice entries (TS emits one for every non-root device).
func verifyUserChainEntry(pubkeyID string, trusted *crypto.TrustedPubkey) error {
	if trusted == nil || trusted.Pubkey == nil {
		return errors.New("trust: trusted pubkey chain broken")
	}
	if trusted.Type == "root" {
		return fmt.Errorf("trust: root tuple in user trust chain at %q", pubkeyID)
	}
	hash, err := crypto.PubkeyHash(trusted.Pubkey)
	if err != nil {
		return err
	}
	if hash != pubkeyID {
		return fmt.Errorf("trust: trust chain entry %q does not match its pubkey hash", pubkeyID)
	}
	if trusted.Type == "orgUserDevice" && trusted.InvitePubkey == nil {
		return fmt.Errorf("trust: orgUserDevice trust chain entry %q has no invite pubkey", pubkeyID)
	}
	return nil
}

// verifyRootChainEntry enforces that a trusted-root anchor is a real root
// tuple keyed by its own pubkey hash.
func verifyRootChainEntry(pubkeyID string, trusted *crypto.TrustedPubkey) error {
	if trusted == nil || trusted.Pubkey == nil {
		return errors.New("trust: trusted root entry is missing its pubkey")
	}
	if trusted.Type != "root" {
		return fmt.Errorf("trust: trusted root entry %q is not a root tuple", pubkeyID)
	}
	hash, err := crypto.PubkeyHash(trusted.Pubkey)
	if err != nil {
		return err
	}
	if hash != pubkeyID {
		return fmt.Errorf("trust: trusted root entry %q does not match its pubkey hash", pubkeyID)
	}
	return nil
}

// VerifyRootPubkeyReplacement checks a root-pubkey replacement: the replacing
// chain must be signed by the replacing (new root) pubkey and must walk back to
// the currently trusted root. TS: verifyRootPubkeyReplacement().
//
// TS semantics note: the replacement chain ends at the *previous* root; the
// new root is trusted once the replacement is processed.
func VerifyRootPubkeyReplacement(trustedRoot *crypto.TrustChain, replacement *RootPubkeyReplacement) error {
	if trustedRoot == nil {
		return errors.New("trust: trusted root chain is required")
	}
	if replacement == nil {
		return errors.New("trust: root pubkey replacement is required")
	}
	if replacement.ReplacingPubkey == nil {
		return errors.New("trust: replacing pubkey is required")
	}
	if replacement.SignedReplacingTrustChain == nil {
		return errors.New("trust: signed replacing trust chain is required")
	}

	replacingChain, err := VerifySignedTrustChain(replacement.SignedReplacingTrustChain, replacement.ReplacingPubkey)
	if err != nil {
		return err
	}
	return VerifyPubkeyWithTrustChain(replacement.ReplacingPubkey, trustedRoot, replacingChain)
}
