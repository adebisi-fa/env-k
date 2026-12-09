package server

// CREATE_RECOVERY_KEY (task 7.3c): a 12-word phrase seals the recovery
// privkey; the recovery pubkey is signed by the device, the trusted root is
// signed by the recovery key, and the env keys the user can read are wrapped
// for it (core_process handlers/recovery_keys.ts:567-614).

import (
	"encoding/json"
	"errors"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const actionCreateRecoveryKey = "envkey/client/CREATE_RECOVERY_KEY"

// trustChainFromRoot converts the account's RootTrustChain map (pubkeyId →
// ["root", pubkey]) into the SDK's ordered TrustChain.
func trustChainFromRoot(trustedRoot map[string]any) (*crypto.TrustChain, error) {
	chain := &crypto.TrustChain{}
	for pubkeyID, raw := range trustedRoot {
		entry := asSlice(raw)
		if len(entry) < 2 {
			return nil, errors.New("invalid trustedRoot entry")
		}
		pubkey, err := decodePubkey(entry[1])
		if err != nil {
			return nil, err
		}
		chain.Entries = append(chain.Entries, crypto.TrustEntry{
			PubkeyID: pubkeyID,
			Trusted:  crypto.TrustedPubkey{Type: asString(entry[0]), Pubkey: pubkey},
		})
	}
	return chain, nil
}

func (s *stateStore) createRecoveryKey(accountID, clientID string, client any, api apiPoster) (any, error) {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return nil, errors.New("Action requires authentication")
	}
	c := s.clientSlice(clientID)
	c["isGeneratingRecoveryKey"] = true
	delete(c, "generateRecoveryKeyError")
	end := func() { delete(c, "isGeneratingRecoveryKey") }
	fail := func(err error) (any, error) {
		c["generateRecoveryKeyError"] = clientError(err)
		end()
		return nil, err
	}

	info, err := s.actorKeyInfo(accountID)
	if err != nil {
		return fail(err)
	}
	phrase, err := crypto.GenerateRecoveryPhrase()
	if err != nil {
		return fail(err)
	}
	chain, err := trustChainFromRoot(info.trustedRoot)
	if err != nil {
		return fail(err)
	}
	artifacts, _, err := crypto.NewRecoveryKey(info.hostURL, phrase, info.privkey, chain)
	if err != nil {
		return fail(err)
	}
	signedPubkeyRaw, err := orderedPubkeyJSON(artifacts.RecoveryKey.Pubkey)
	if err != nil {
		return fail(err)
	}
	envParams, err := s.encryptedKeyParamsForDeviceOrInvitee(accountID,
		artifacts.RecoveryKey.Pubkey, info.userID, nil, client, api)
	if err != nil {
		return fail(err)
	}

	requestPayload := map[string]any{
		"recoveryKey": map[string]any{
			"identityHash": artifacts.RecoveryKey.IdentityHash,
			"pubkey":       rawJSONValue(signedPubkeyRaw),
			"encryptedPrivkey": map[string]any{
				"data":  artifacts.RecoveryKey.EncryptedPrivkey.Data,
				"nonce": artifacts.RecoveryKey.EncryptedPrivkey.Nonce,
			},
		},
		"signedTrustedRoot": map[string]any{"data": artifacts.SignedTrustedRoot.Data},
	}
	for key, value := range envParams {
		requestPayload[key] = value
	}

	graphUpdatedAt := s.graphUpdatedAt(accountID)
	res, err := api.postAPIAction(s, accountID, "envkey/api/CREATE_RECOVERY_KEY",
		requestPayload, client, []string{"orgAction"}, graphUpdatedAt, nil)
	if err != nil {
		return fail(err)
	}
	if graph, ok := res["graph"].(map[string]any); ok {
		acct["graph"] = graph
		acct["graphUpdatedAt"] = res["graphUpdatedAt"]
		s.clearOrphanedEnvUpdates(accountID)
	} else if diffsRaw, ok := res["diffs"]; ok {
		patched, err := applyGraphPatch(acct["graph"], diffsRaw)
		if err != nil {
			return fail(err)
		}
		acct["graph"] = patched
		acct["graphUpdatedAt"] = res["graphUpdatedAt"]
		s.clearOrphanedEnvUpdates(accountID)
	}

	result := map[string]any{"encryptionKey": phrase}
	c["generatedRecoveryKey"] = result
	end()
	return result, nil
}

func rawJSONValue(raw []byte) map[string]any {
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}
