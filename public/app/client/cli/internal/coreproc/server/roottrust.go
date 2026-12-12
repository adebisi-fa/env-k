package server

// Root trust maintenance parity: clear revoked/outdated trusted session
// pubkeys after graph updates and process queued root pubkey replacements
// (lib/trust/index.ts:440-608, handlers/crypto.ts:86-173).

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

func (s *stateStore) clearRevokedOrOutdatedSessionPubkeys(accountID string) {
	acct := s.accountStates[accountID]
	if acct == nil {
		return
	}
	sessions := asMap(acct["trustedSessionPubkeys"])
	if len(sessions) == 0 {
		return
	}
	graph := s.graph(accountID)
	for trustedID := range sessions {
		keyableID := ""
		for id, raw := range graph {
			obj := asMap(raw)
			if obj == nil {
				continue
			}
			hash, err := rawPubkeyHash(obj["pubkey"])
			if err == nil && hash == trustedID {
				keyableID = id
				break
			}
		}
		if keyableID == "" {
			delete(sessions, trustedID)
			continue
		}
		attrs, err := trustAttrsFor(s, accountID, keyableID)
		if err != nil {
			// Types outside the recorded keyable subset cannot be evaluated;
			// unsupported is not revoked.
			if strings.Contains(err.Error(), "outside the recorded session subset") {
				continue
			}
			delete(sessions, trustedID)
			continue
		}
		if !s.alreadyTrusted(accountID, attrs) {
			delete(sessions, trustedID)
		}
	}
}

// verifyPubkeyWithTrustChain is the Go port of lib/trust
// verifyPubkeyWithTrustChain.
func verifyPubkeyWithTrustChain(verifyPubkey *crypto.Pubkey, trustedRoot, trustChain map[string]any) error {
	checked := map[string]bool{}
	current := verifyPubkey
	currentID, err := pubkeyHash(current)
	if err != nil {
		return err
	}
	for i := 0; i < 64; i++ {
		if checked[currentID] {
			return errors.New("circular trust chain")
		}
		checked[currentID] = true
		if _, ok := trustedRoot[currentID]; ok {
			return nil
		}
		trusted := asSlice(trustChain[currentID])
		if len(trusted) < 3 {
			return errors.New("trusted pubkey chain broken")
		}
		var invitePubkey *crypto.Pubkey
		signerID := ""
		if asString(trusted[0]) == "orgUserDevice" {
			if len(trusted) < 4 {
				return errors.New("trusted pubkey chain broken")
			}
			invitePubkey, err = decodePubkey(trusted[2])
			if err != nil {
				return err
			}
			signerID = asString(trusted[3])
		} else {
			signerID = asString(trusted[2])
		}
		signerRaw := trustChain[signerID]
		if signerRaw == nil {
			signerRaw = trustedRoot[signerID]
		}
		signerEntry := asSlice(signerRaw)
		if len(signerEntry) < 2 {
			return errors.New("trusted pubkey chain broken")
		}
		signerPubkey, err := decodePubkey(signerEntry[1])
		if err != nil {
			return err
		}
		if invitePubkey != nil {
			if err := crypto.VerifyPubkeySignature(current, invitePubkey); err != nil {
				return err
			}
			if err := crypto.VerifyPubkeySignature(invitePubkey, signerPubkey); err != nil {
				return err
			}
		} else if err := crypto.VerifyPubkeySignature(current, signerPubkey); err != nil {
			return err
		}
		if asString(signerEntry[0]) == "root" {
			return nil
		}
		current = signerPubkey
		currentID = signerID
	}
	return errors.New("trusted pubkey chain too deep")
}

// processRootPubkeyReplacements verifies queued replacements, adds them to the
// trusted root, commits the signed root, and removes the queued objects.
func (s *stateStore) processRootPubkeyReplacements(accountID string, commit bool, client any, api apiPoster) error {
	acct := s.accountStates[accountID]
	if acct == nil {
		return errors.New("account state missing")
	}
	trustedRoot := asMap(acct["trustedRoot"])
	if trustedRoot == nil {
		return errors.New("trustedRoot undefined")
	}
	var replacementIDs []any
	for id, raw := range s.graph(accountID) {
		obj := asMap(raw)
		if obj == nil || asString(obj["type"]) != "rootPubkeyReplacement" {
			continue
		}
		replacingPubkey, err := decodePubkey(obj["replacingPubkey"])
		if err != nil {
			return err
		}
		signed := asMap(obj["signedReplacingTrustChain"])
		sealed, err := base64.StdEncoding.DecodeString(asString(signed["data"]))
		if err != nil {
			return err
		}
		clear, err := crypto.VerifySignedCleartext(sealed, replacingPubkey)
		if err != nil {
			return fmt.Errorf("replacement trust chain: %w", err)
		}
		chain, err := decodeJSONMap(clear)
		if err != nil {
			return err
		}
		if err := verifyPubkeyWithTrustChain(replacingPubkey, trustedRoot, chain); err != nil {
			return fmt.Errorf("replacement trust chain: %w", err)
		}
		hash, err := pubkeyHash(replacingPubkey)
		if err != nil {
			return err
		}
		trustedRoot[hash] = []any{"root", obj["replacingPubkey"]}
		replacementIDs = append(replacementIDs, id)
	}
	if len(replacementIDs) == 0 || !commit {
		return nil
	}

	privkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return err
	}
	signedRoot, err := crypto.SignJsonTS(trustedRoot, privkey)
	if err != nil {
		return err
	}
	if _, err := api.postAPIAction(s, accountID, "envkey/api/UPDATE_TRUSTED_ROOT_PUBKEY",
		map[string]any{
			"signedTrustedRoot": map[string]any{"data": signedRoot.Data},
			"replacementIds":    replacementIDs,
		}, client, []string{"authAction"}, nil, nil); err != nil {
		return err
	}
	graph := s.graph(accountID)
	for _, id := range replacementIDs {
		delete(graph, asString(id))
	}
	return nil
}

// afterGraphUpdate applies the handler.ts success reducers: clear stale
// session pubkeys, then process queued root replacements.
func (s *stateStore) afterGraphUpdate(accountID string, commit bool, client any, api apiPoster) error {
	acct := s.accountStates[accountID]
	if acct == nil {
		return nil
	}
	if len(asMap(acct["trustedRoot"])) == 0 {
		return nil
	}
	s.clearRevokedOrOutdatedSessionPubkeys(accountID)
	return s.processRootPubkeyReplacements(accountID, commit, client, api)
}
