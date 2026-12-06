package crypto

import (
	"errors"
	"fmt"
)

// ConfigEnvelope is the crypto-level content of one config write, the part of
// TS envParamsForEnvironments / encryptedKeyParamsForEnvironments that does not
// depend on graph state.
//
// A "composite" is the TS getUserEncryptedKeyOrBlobComposite id of a config
// part, e.g. "<environmentId>||env", "<environmentId>||meta",
// "<environmentId>||inherits", "<environmentId>||changesets", or
// "<environmentId>||inheritanceOverrides||<baseEnvironmentId>". The Go crypto
// layer treats it as an opaque string; group 3/4 own the graph-to-path mapping.
//
//	Keys[composite]                    per-config symmetric key string
//	                                   (TS environmentKeysByComposite /
//	                                   changesetKeysByEnvironmentId). Local
//	                                   plaintext key material: never send it
//	                                   to the API; only Blobs and
//	                                   WrappedKeys are wire data.
//	Blobs[composite]                   encrypted part plaintext
//	                                   (TS blobs.* / changesetsById.*.data,
//	                                   produced by encryptSymmetricWithKey)
//	WrappedKeys[keyableId][composite]  part key box-sealed to a keyable
//	                                   (TS keys.*.data, produced by
//	                                   encrypt({data: key, pubkey, privkey}))
type ConfigEnvelope struct {
	Keys        map[string]string                   `json:"keys"`
	Blobs       map[string]EncryptedData            `json:"blobs"`
	WrappedKeys map[string]map[string]EncryptedData `json:"wrappedKeys"`
}

// KeyableKeyTarget is one keyable recipient of config keys. The TS oracle
// derives these from the graph (devices, invites, local keys, servers,
// generated envkeys); the crypto layer takes them as an explicit set so it
// never reimplements graph/queueing logic.
//
// A nil Parts slice wraps every part currently in the envelope. A non-nil
// slice wraps exactly those composites (TS wraps only the parts a keyable may
// read: a local key gets localOverrides, a sub-environment keyable gets
// subEnv/parent env, and so on).
type KeyableKeyTarget struct {
	Id     string
	Pubkey *Pubkey
	Parts  []string
}

// NewConfigEnvelope seals each plaintext part under a fresh per-part key and
// wraps those keys for the given keyables. Mirrors the initEnvs / rotateKeys
// path of TS envParamsForEnvironments: every part gets its own random key.
func NewConfigEnvelope(plaintexts map[string][]byte, keyables []KeyableKeyTarget, sender *Privkey) (*ConfigEnvelope, error) {
	keys := make(map[string]string, len(plaintexts))
	for composite := range plaintexts {
		key, err := GenerateSymmetricKey()
		if err != nil {
			return nil, err
		}
		keys[composite] = key
	}
	return SealConfigEnvelope(plaintexts, keys, keyables, sender)
}

// SealConfigEnvelope seals parts with caller-supplied keys and wraps them for
// the given keyables. Mirrors the non-rotating branch of TS
// envParamsForEnvironments (pending updates, reencryptChangesets=false):
// existing per-part keys are reused, so wrappers already on the server remain
// valid. Pass nil keyables when only blobs are being re-encrypted.
func SealConfigEnvelope(plaintexts map[string][]byte, keys map[string]string, keyables []KeyableKeyTarget, sender *Privkey) (*ConfigEnvelope, error) {
	envelope := &ConfigEnvelope{
		Keys:        make(map[string]string, len(plaintexts)),
		Blobs:       make(map[string]EncryptedData, len(plaintexts)),
		WrappedKeys: make(map[string]map[string]EncryptedData),
	}
	for composite, plaintext := range plaintexts {
		key, ok := keys[composite]
		if !ok || key == "" {
			return nil, fmt.Errorf("crypto: missing encryption key for config part %q", composite)
		}
		envelope.Keys[composite] = key
		envelope.Blobs[composite] = *EncryptSymmetric(plaintext, []byte(key))
	}
	if err := envelope.WrapKeys(keyables, sender); err != nil {
		return nil, err
	}
	return envelope, nil
}

// WrapKeys box-seals every selected part key to each keyable's encryption
// pubkey. It is the loop over keyableParents in TS
// encryptedKeyParamsForEnvironments. Existing wrappers for the same
// keyable/part are replaced; unrelated wrappers are kept.
func (envelope *ConfigEnvelope) WrapKeys(keyables []KeyableKeyTarget, sender *Privkey) error {
	if len(keyables) == 0 {
		return nil
	}
	if sender == nil {
		return errors.New("crypto: sender privkey required to wrap config keys")
	}
	if envelope.WrappedKeys == nil {
		envelope.WrappedKeys = make(map[string]map[string]EncryptedData)
	}
	for _, keyable := range keyables {
		if keyable.Pubkey == nil {
			return fmt.Errorf("crypto: keyable %q has no pubkey", keyable.Id)
		}
		parts := keyable.Parts
		if parts == nil {
			parts = make([]string, 0, len(envelope.Keys))
			for composite := range envelope.Keys {
				parts = append(parts, composite)
			}
		}
		for _, composite := range parts {
			key, ok := envelope.Keys[composite]
			if !ok || key == "" {
				return fmt.Errorf("crypto: cannot wrap missing key for config part %q", composite)
			}
			wrapped, err := Encrypt([]byte(key), keyable.Pubkey, sender)
			if err != nil {
				return err
			}
			byPart := envelope.WrappedKeys[keyable.Id]
			if byPart == nil {
				byPart = make(map[string]EncryptedData)
				envelope.WrappedKeys[keyable.Id] = byPart
			}
			byPart[composite] = *wrapped
		}
	}
	return nil
}

// RotateKeys is the crypto-level "rolling keys" primitive. For every listed
// composite it generates a fresh symmetric key, re-seals the supplied
// plaintext, drops all wrappers of the old key, and then wraps the new keys for
// the given keyables. Unlisted parts keep their key, ciphertext and wrappers.
// Mirrors the rotateKeys/reencryptChangesets branch of TS
// envParamsForEnvironments + REENCRYPT_ENVS: old wrappers open the old key,
// which no longer opens the new ciphertext, while the plaintext is unchanged.
func (envelope *ConfigEnvelope) RotateKeys(composites []string, plaintexts map[string][]byte, keyables []KeyableKeyTarget, sender *Privkey) error {
	if envelope.Keys == nil {
		envelope.Keys = make(map[string]string)
	}
	if envelope.Blobs == nil {
		envelope.Blobs = make(map[string]EncryptedData)
	}
	for _, composite := range composites {
		plaintext, ok := plaintexts[composite]
		if !ok {
			return fmt.Errorf("crypto: missing plaintext for rotated config part %q", composite)
		}
		key, err := GenerateSymmetricKey()
		if err != nil {
			return err
		}
		envelope.Keys[composite] = key
		envelope.Blobs[composite] = *EncryptSymmetric(plaintext, []byte(key))
		for _, byPart := range envelope.WrappedKeys {
			delete(byPart, composite)
		}
	}
	return envelope.WrapKeys(keyables, sender)
}

// DecryptBlob opens a sealed config part with the envelope's own key. Mirrors
// TS decryptSymmetricWithKey for a blob path.
func (envelope *ConfigEnvelope) DecryptBlob(composite string) ([]byte, error) {
	key, ok := envelope.Keys[composite]
	if !ok || key == "" {
		return nil, fmt.Errorf("crypto: missing encryption key for config part %q", composite)
	}
	blob, ok := envelope.Blobs[composite]
	if !ok {
		return nil, fmt.Errorf("crypto: missing blob for config part %q", composite)
	}
	return DecryptSymmetric(&blob, []byte(key))
}

// UnwrapKey opens the envelope's wrapped key for a keyable and config part.
// sender is the pubkey of the wrapping identity (the encrypting device/keyable
// in TS encrypt({data: key, pubkey, privkey})); recipient is that keyable's
// privkey. It does not verify trust; call trust.VerifyTrustedKeyable for that.
func (envelope *ConfigEnvelope) UnwrapKey(keyableId, composite string, recipient *Privkey, sender *Pubkey) (string, error) {
	byPart, ok := envelope.WrappedKeys[keyableId]
	if !ok {
		return "", fmt.Errorf("crypto: no wrapped keys for keyable %q", keyableId)
	}
	wrapped, ok := byPart[composite]
	if !ok {
		return "", fmt.Errorf("crypto: no wrapped key for keyable %q config part %q", keyableId, composite)
	}
	if recipient == nil || sender == nil {
		return "", errors.New("crypto: recipient privkey and sender pubkey required")
	}
	key, err := Decrypt(&wrapped, sender, recipient)
	if err != nil {
		return "", err
	}
	return string(key), nil
}
