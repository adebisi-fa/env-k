package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// wirePubkey is Crypto.Pubkey in TS property order (signingKey, encryptionKey)
// with the optional signature; sha256(JSON.stringify(pubkey)) is the pubkey id
// both implementations use.
type wirePubkey struct {
	Keys      crypto.EncryptionAndSigningKeys `json:"keys"`
	Signature string                          `json:"signature,omitempty"`
}

func decodePubkey(raw any) (*crypto.Pubkey, error) {
	bytes, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var pubkey crypto.Pubkey
	if err := json.Unmarshal(bytes, &pubkey); err != nil {
		return nil, err
	}
	if pubkey.Keys.SigningKey == "" {
		return nil, errors.New("pubkey has no signingKey")
	}
	return &pubkey, nil
}

func pubkeyHash(pubkey *crypto.Pubkey) (string, error) {
	raw, err := json.Marshal(wirePubkey{Keys: pubkey.Keys, Signature: pubkey.Signature})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func rawPubkeyHash(raw any) (string, error) {
	pubkey, err := decodePubkey(raw)
	if err != nil {
		return "", err
	}
	return pubkeyHash(pubkey)
}

func jsonEqual(a, b any) bool {
	left, err := json.Marshal(a)
	if err != nil {
		return false
	}
	right, err := json.Marshal(b)
	if err != nil {
		return false
	}
	return string(left) == string(right)
}

// verifySignedTrustedRoot mirrors verifySignedTrustedRootPubkey: the current
// device's pubkey verifies the sealed trust chain returned by GET_SESSION, and
// the verified chain becomes state.trustedRoot.
// decodeSignedTrustedRoot verifies a signed trusted root against the given
// pubkey and returns the chain without mutating account state.
func decodeSignedTrustedRoot(signedRoot any, pubkeyRaw any) (map[string]any, error) {
	signed := asMap(signedRoot)
	data := asString(signed["data"])
	if data == "" {
		return nil, errors.New("signedTrustedRoot undefined")
	}
	pubkey, err := decodePubkey(pubkeyRaw)
	if err != nil {
		return nil, err
	}
	sealed, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, err
	}
	clear, err := crypto.VerifySignedCleartext(sealed, pubkey)
	if err != nil {
		return nil, fmt.Errorf("signedTrustedRoot: %w", err)
	}
	chain, err := decodeJSONMap(clear)
	if err != nil {
		return nil, fmt.Errorf("signedTrustedRoot content: %w", err)
	}
	return chain, nil
}

// verifySignedTrustedRootWithPubkey verifies a signed trusted root against an
// explicit pubkey and stores it on the account.
func (s *stateStore) verifySignedTrustedRootWithPubkey(accountID string, signedRoot any, pubkeyRaw any) error {
	acct := s.accountStates[accountID]
	if acct == nil {
		return errors.New("account state missing")
	}
	chain, err := decodeSignedTrustedRoot(signedRoot, pubkeyRaw)
	if err != nil {
		return err
	}
	acct["trustedRoot"] = chain
	return nil
}

func (s *stateStore) verifySignedTrustedRoot(accountID string) error {
	acct := s.accountStates[accountID]
	if acct == nil {
		return errors.New("account state missing")
	}
	if trusted, ok := acct["trustedRoot"].(map[string]any); ok && len(trusted) > 0 {
		return nil
	}
	signed, _ := acct["signedTrustedRoot"].(map[string]any)
	data, _ := signed["data"].(string)
	if data == "" {
		return errors.New("signedTrustedRoot undefined")
	}
	_, _, _, deviceID, _ := s.authIDs(accountID)
	graph := s.graph(accountID)
	device, _ := graph[deviceID].(map[string]any)
	if device == nil {
		return errors.New("current device not found in graph")
	}
	pubkey, err := decodePubkey(device["pubkey"])
	if err != nil {
		return err
	}
	sealed, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return err
	}
	clear, err := crypto.VerifySignedCleartext(sealed, pubkey)
	if err != nil {
		return fmt.Errorf("signedTrustedRoot: %w", err)
	}
	chain, err := decodeJSONMap(clear)
	if err != nil {
		return fmt.Errorf("signedTrustedRoot content: %w", err)
	}
	acct["trustedRoot"] = chain
	return nil
}

type trustAttrs struct {
	pubkeyID         string
	keyableType      string
	pubkey           *crypto.Pubkey
	invitePubkey     *crypto.Pubkey
	signedByID       string
	signedByPubkeyID string
	isRoot           bool
}

func trustAttrsFor(store *stateStore, accountID, keyableID string) (*trustAttrs, error) {
	graph := store.graph(accountID)
	obj, _ := graph[keyableID].(map[string]any)
	if obj == nil {
		return nil, fmt.Errorf("keyable %s not found", keyableID)
	}
	kind, _ := obj["type"].(string)
	pubkey, err := decodePubkey(obj["pubkey"])
	if err != nil {
		return nil, fmt.Errorf("keyable %s: %w", keyableID, err)
	}
	hash, err := pubkeyHash(pubkey)
	if err != nil {
		return nil, err
	}
	attrs := &trustAttrs{keyableType: kind, pubkey: pubkey, pubkeyID: hash}

	str := func(m map[string]any, k string) string {
		v, _ := m[k].(string)
		return v
	}

	switch kind {
	case "orgUserDevice":
		if str(obj, "approvedByType") == "creator" || truthy(obj["isRoot"]) {
			attrs.isRoot = true
			break
		}
		intermediateID := ""
		switch str(obj, "approvedByType") {
		case "invite":
			intermediateID = str(obj, "inviteId")
		case "deviceGrant":
			intermediateID = str(obj, "deviceGrantId")
		case "recoveryKey":
			intermediateID = str(obj, "recoveryKeyId")
		}
		intermediate, _ := graph[intermediateID].(map[string]any)
		if intermediate == nil {
			return nil, fmt.Errorf("device %s: approval keyable %q not found", keyableID, intermediateID)
		}
		invitePubkey, err := decodePubkey(intermediate["pubkey"])
		if err != nil {
			return nil, err
		}
		attrs.invitePubkey = invitePubkey
		attrs.signedByID = str(intermediate, "signedById")
	case "cliUser", "invite", "deviceGrant", "recoveryKey":
		attrs.signedByID = str(obj, "signedById")
	default:
		return nil, fmt.Errorf("keyable type %q is outside the recorded session subset", kind)
	}

	if attrs.signedByID != "" {
		signer, _ := graph[attrs.signedByID].(map[string]any)
		if signer == nil {
			return nil, fmt.Errorf("signer %s not found for keyable %s", attrs.signedByID, keyableID)
		}
		signerPubkey, err := decodePubkey(signer["pubkey"])
		if err != nil {
			return nil, err
		}
		attrs.signedByPubkeyID, err = pubkeyHash(signerPubkey)
		if err != nil {
			return nil, err
		}
	}
	return attrs, nil
}

func (a *trustAttrs) trustedValue() []any {
	kind := a.keyableType
	if a.isRoot {
		kind = "root"
	}
	value := []any{kind, mustRawPubkey(a.pubkey)}
	if a.invitePubkey != nil {
		value = append(value, mustRawPubkey(a.invitePubkey))
	}
	if a.signedByPubkeyID != "" {
		value = append(value, a.signedByPubkeyID)
	}
	return value
}

// mustRawPubkey converts a pubkey to the generic JSON shape (map) so stored
// trustedSessionPubkeys values marshal like the TS state (no empty signature).
func mustRawPubkey(pubkey *crypto.Pubkey) any {
	raw, _ := json.Marshal(wirePubkey{Keys: pubkey.Keys, Signature: pubkey.Signature})
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func (s *stateStore) alreadyTrusted(accountID string, attrs *trustAttrs) bool {
	acct := s.accountStates[accountID]
	if acct == nil {
		return false
	}
	expected := attrs.trustedValue()
	if attrs.isRoot {
		root, _ := acct["trustedRoot"].(map[string]any)
		stored, ok := root[attrs.pubkeyID]
		return ok && jsonEqual(stored, expected)
	}
	sessions, _ := acct["trustedSessionPubkeys"].(map[string]any)
	stored, ok := sessions[attrs.pubkeyID]
	return ok && jsonEqual(stored, expected)
}

func verifyKeyableSignatures(store *stateStore, accountID, keyableID string, attrs *trustAttrs) error {
	if attrs.isRoot {
		return nil
	}
	graph := store.graph(accountID)
	signer, _ := graph[attrs.signedByID].(map[string]any)
	if signer == nil {
		return fmt.Errorf("signer %s not found", attrs.signedByID)
	}
	signerPubkey, err := decodePubkey(signer["pubkey"])
	if err != nil {
		return err
	}
	if attrs.invitePubkey != nil {
		if err := crypto.VerifyPubkeySignature(attrs.pubkey, attrs.invitePubkey); err != nil {
			return err
		}
		return crypto.VerifyPubkeySignature(attrs.invitePubkey, signerPubkey)
	}
	return crypto.VerifyPubkeySignature(attrs.pubkey, signerPubkey)
}

// verifyOrgKeyable is the Go port of core_process/src/lib/trust/index.ts: walk
// the signer chain to an already-trusted keyable, verifying signatures, then
// record every newly trusted link in account.trustedSessionPubkeys.
func (s *stateStore) verifyOrgKeyable(accountID, keyableID string) error {
	acct := s.accountStates[accountID]
	if acct == nil {
		return errors.New("account state missing")
	}
	if root, _ := acct["trustedRoot"].(map[string]any); len(root) == 0 {
		return errors.New("verified trustedRoot required")
	}
	initial, err := trustAttrsFor(s, accountID, keyableID)
	if err != nil {
		return err
	}
	if s.alreadyTrusted(accountID, initial) {
		return nil
	}

	chain := []*trustAttrs{initial}
	currentID := initial.signedByID
	for i := 0; i < 32; i++ {
		if currentID == "" {
			return fmt.Errorf("keyable %s could not be verified", keyableID)
		}
		attrs, err := trustAttrsFor(s, accountID, currentID)
		if err != nil {
			return err
		}
		if err := verifyKeyableSignatures(s, accountID, currentID, attrs); err != nil {
			return fmt.Errorf("keyable %s chain: %w", keyableID, err)
		}
		if s.alreadyTrusted(accountID, attrs) {
			sessions, _ := acct["trustedSessionPubkeys"].(map[string]any)
			if sessions == nil {
				sessions = map[string]any{}
				acct["trustedSessionPubkeys"] = sessions
			}
			for _, link := range chain {
				sessions[link.pubkeyID] = link.trustedValue()
			}
			return nil
		}
		chain = append(chain, attrs)
		currentID = attrs.signedByID
	}
	return fmt.Errorf("keyable %s trust chain too deep", keyableID)
}

// verifySessionKeyables verifies every active env keyable reachable in the
// recorded graph (devices, invites, device grants, recovery keys, CLI users).
// Task 4.2's recorded commit publishes exactly these; local keys/servers are
// outside the trace and would be added by the keyable-parents task.
func (s *stateStore) verifySessionKeyables(accountID string) error {
	graph := s.graph(accountID)
	for id, raw := range graph {
		obj, _ := raw.(map[string]any)
		if obj == nil {
			continue
		}
		kind, _ := obj["type"].(string)
		switch kind {
		case "invite":
			if _, accepted := obj["acceptedAt"]; accepted {
				continue
			}
		case "deviceGrant":
			if _, accepted := obj["acceptedAt"]; accepted {
				continue
			}
		case "orgUserDevice", "cliUser", "recoveryKey":
		default:
			continue
		}
		if obj["deletedAt"] != nil && obj["deletedAt"] != json.Number("0") {
			if n, ok := numberInt(obj["deletedAt"]); !ok || n != 0 {
				continue
			}
		}
		if obj["deactivatedAt"] != nil {
			if n, ok := numberInt(obj["deactivatedAt"]); ok && n != 0 {
				continue
			}
		}
		if err := s.verifyOrgKeyable(accountID, id); err != nil {
			return err
		}
	}
	return nil
}
