package crypto

// JSON parsing for the signed trust-chain wire format introduced in
// signed_payload.go (task 2.2). The types' MarshalJSON is order-preserving;
// these UnmarshalJSON methods preserve the wire order too, so a chain parsed
// from a captured TS artifact re-serializes to the exact signed bytes.
//
// TS oracle: public/app/core/src/types/trust.ts (tuple shapes) and
// public/app/core/src/lib/client/trust.ts getPubkeyHash.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

// UnmarshalJSON parses one trust-chain value, validating the tuple arity that
// TS's TrustedPubkey union guarantees:
//
//	["root", pubkey]                                  (2)
//	["cliUser"|"recoveryKey"|"invite"|"deviceGrant"|
//	 "generatedEnvkey", pubkey, signedById]            (3)
//	["orgUserDevice", pubkey, invitePubkey, signedById] (4)
func (trusted *TrustedPubkey) UnmarshalJSON(data []byte) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(data, &parts); err != nil {
		return fmt.Errorf("crypto: trust chain value must be an array: %w", err)
	}
	if len(parts) < 2 {
		return errors.New("crypto: trust chain value needs at least type and pubkey")
	}

	var entryType string
	if err := json.Unmarshal(parts[0], &entryType); err != nil {
		return fmt.Errorf("crypto: trust chain entry type must be a string: %w", err)
	}
	if entryType == "" {
		return errors.New("crypto: trust chain entry type is empty")
	}

	var pubkey Pubkey
	if err := json.Unmarshal(parts[1], &pubkey); err != nil {
		return fmt.Errorf("crypto: invalid trust chain pubkey: %w", err)
	}

	parsed := TrustedPubkey{Type: entryType, Pubkey: &pubkey}
	switch {
	case entryType == "root":
		if len(parts) != 2 {
			return fmt.Errorf("crypto: root trust chain entry must have 2 elements, got %d", len(parts))
		}
	case entryType == "orgUserDevice":
		if len(parts) != 4 {
			return fmt.Errorf("crypto: orgUserDevice trust chain entry must have 4 elements, got %d", len(parts))
		}
		var invitePubkey Pubkey
		if err := json.Unmarshal(parts[2], &invitePubkey); err != nil {
			return fmt.Errorf("crypto: invalid trust chain invite pubkey: %w", err)
		}
		parsed.InvitePubkey = &invitePubkey
		if err := json.Unmarshal(parts[3], &parsed.SignedByID); err != nil {
			return fmt.Errorf("crypto: trust chain signedById must be a string: %w", err)
		}
	case len(parts) == 3:
		if err := json.Unmarshal(parts[2], &parsed.SignedByID); err != nil {
			return fmt.Errorf("crypto: trust chain signedById must be a string: %w", err)
		}
	default:
		return fmt.Errorf("crypto: %s trust chain entry must have 3 elements, got %d", entryType, len(parts))
	}

	*trusted = parsed
	return nil
}

// UnmarshalJSON parses an ordered trust-chain object, preserving key order.
func (chain *TrustChain) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return errors.New("crypto: trust chain must be a JSON object")
	}

	entries := make([]TrustEntry, 0)
	seen := make(map[string]struct{})
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := keyToken.(string)
		if !ok {
			return errors.New("crypto: trust chain key must be a string")
		}
		if _, duplicate := seen[key]; duplicate {
			return fmt.Errorf("crypto: duplicate trust chain entry %q", key)
		}
		seen[key] = struct{}{}

		var trusted TrustedPubkey
		if err := decoder.Decode(&trusted); err != nil {
			return fmt.Errorf("crypto: invalid trust chain entry %q: %w", key, err)
		}
		entries = append(entries, TrustEntry{PubkeyID: key, Trusted: trusted})
	}

	if _, err := decoder.Token(); err != nil {
		return err
	}

	chain.Entries = entries
	return nil
}

// Lookup returns the entry for a pubkey id, mirroring index access on the TS
// trust-chain objects.
func (chain *TrustChain) Lookup(pubkeyID string) (*TrustedPubkey, bool) {
	if chain == nil {
		return nil, false
	}
	for i := range chain.Entries {
		if chain.Entries[i].PubkeyID == pubkeyID {
			return &chain.Entries[i].Trusted, true
		}
	}
	return nil, false
}

// PubkeyHash mirrors TS getPubkeyHash(): hex sha256(JSON.stringify(pubkey)).
// TS serializes an unsigned key without a signature field, so this uses the
// same omit-empty wire shape as the trust-chain serializer.
func PubkeyHash(pubkey *Pubkey) (string, error) {
	if pubkey == nil {
		return "", errors.New("crypto: pubkey is required")
	}
	encoded, err := marshalJSONNoHTMLEscape(wirePubkeyFrom(pubkey))
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}
