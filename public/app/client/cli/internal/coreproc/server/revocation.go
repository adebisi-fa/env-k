package server

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const actionProcessRevocationRequests = "envkey/client/PROCESS_REVOCATION_REQUESTS"
const actionRevokeTrustedPubkeys = "envkey/api/REVOKE_TRUSTED_PUBKEYS"

// processRevocationRequests mirrors handlers/crypto.ts: sign the keyables
// signed by each revoked pubkey and post REVOKE_TRUSTED_PUBKEYS. Root
// replacement also re-anchors trustedRoot at the current user's pubkey.
func (s *stateStore) processRevocationRequests(accountID, clientID string, payload map[string]any, client any, api apiPoster) (any, error) {
	auth := s.lookupAuth(accountID)
	if auth == nil {
		return nil, errors.New("Authentication and decrypted privkey required")
	}
	privkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return nil, err
	}
	_, userID, _, deviceID, _ := s.authIDs(accountID)
	authID := deviceID
	if authID == "" {
		authID = userID
	}
	graph := s.graph(accountID)

	requests := []map[string]any{}
	for _, raw := range graph {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == "pubkeyRevocationRequest" {
			requests = append(requests, obj)
		}
	}

	byRequestID := map[string]any{}
	signedPubkeys := map[string]any{}
	replacingRoot := false
	for _, request := range requests {
		requestID := asString(request["id"])
		targetID := asString(request["targetId"])
		byRequestID[requestID] = targetID
		if truthy(asMap(graph[targetID])["isRoot"]) {
			replacingRoot = true
		}
		for _, raw := range graph {
			keyable := asMap(raw)
			if keyable == nil || asString(keyable["signedById"]) != targetID {
				continue
			}
			pubkey := asMap(keyable["pubkey"])
			if pubkey == nil {
				continue
			}
			signed, err := signPubkeyMap(pubkey, privkey)
			if err != nil {
				return nil, err
			}
			signedPubkeys[asString(keyable["id"])] = signed
		}
	}

	acct := s.accountStates[accountID]
	var replacingTrustChain any
	var signedTrustedRoot any
	if replacingRoot {
		current := asMap(graph[authID])
		currentPubkey := asMap(current["pubkey"])
		pubkeyID := asString(current["pubkeyId"])
		if currentPubkey == nil || pubkeyID == "" {
			return nil, errors.New("current user pubkey missing")
		}
		acct["trustedRoot"] = map[string]any{
			pubkeyID: []any{"root", currentPubkey},
		}
		if sessionPubkeys := asMap(acct["trustedSessionPubkeys"]); sessionPubkeys != nil {
			delete(sessionPubkeys, pubkeyID)
		}
		chain, err := s.userTrustChain(accountID, authID)
		if err != nil {
			return nil, err
		}
		signedChain, err := crypto.SignJson(chain, privkey)
		if err != nil {
			return nil, err
		}
		replacingTrustChain = map[string]any{"data": signedChain.Data}
		signedRoot, err := crypto.SignJson(acct["trustedRoot"], privkey)
		if err != nil {
			return nil, err
		}
		signedTrustedRoot = map[string]any{"data": signedRoot.Data}
	}

	apiPayload := map[string]any{
		"byRequestId":   byRequestID,
		"signedPubkeys": signedPubkeys,
	}
	if replacingTrustChain != nil {
		apiPayload["replacingRootTrustChain"] = replacingTrustChain
	}
	if signedTrustedRoot != nil {
		apiPayload["signedTrustedRoot"] = signedTrustedRoot
	}

	spec := recordedActionSubset[actionRevokeTrustedPubkeys]
	if _, err := s.proxyGraphAction(accountID, actionRevokeTrustedPubkeys, apiPayload, client, api, spec); err != nil {
		return nil, err
	}
	return nil, nil
}

func (s *stateStore) hasPubkeyRevocationRequests(accountID string) bool {
	for _, raw := range s.graph(accountID) {
		if obj := asMap(raw); obj != nil && asString(obj["type"]) == "pubkeyRevocationRequest" {
			return true
		}
	}
	return false
}

func signPubkeyMap(pubkey map[string]any, privkey *crypto.Privkey) (map[string]any, error) {
	keys := pubkey["keys"]
	signature, err := crypto.SignJsonDetachedTS(keys, privkey)
	if err != nil {
		return nil, err
	}
	signed := map[string]any{"keys": keys, "signature": signature}
	if _, err := json.Marshal(signed); err != nil {
		return nil, fmt.Errorf("encoding signed pubkey: %w", err)
	}
	return signed, nil
}
