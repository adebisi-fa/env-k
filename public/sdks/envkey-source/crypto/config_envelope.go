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
// Parts is mandatory and lists exactly the composites this keyable may read
// (TS wraps only readable parts: a local key gets localOverrides, a
// sub-environment keyable gets subEnv/parent env, a read-only device gets env,
// and so on). A nil Parts slice is an error; there is no implicit "all parts"
// behavior because that would silently hand out inherits/changeset keys.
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
// valid. Pass nil keyables when only blobs are being re-encrypted; the result
// then has no WrappedKeys (it never inherits or rewrites the caller's old
// wrappers).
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
		blob, err := sealSymmetric(plaintext, []byte(key))
		if err != nil {
			return nil, err
		}
		envelope.Keys[composite] = key
		envelope.Blobs[composite] = *blob
	}
	if err := envelope.WrapKeys(keyables, sender); err != nil {
		return nil, err
	}
	return envelope, nil
}

// WrapKeys box-seals every selected part key to each keyable's encryption
// pubkey. It is the loop over keyableParents in TS
// encryptedKeyParamsForEnvironments. Existing wrappers for the same
// keyable/part are replaced; unrelated wrappers are kept. All inputs are
// validated before anything is written, so an invalid target cannot leave a
// half-wrapped envelope.
func (envelope *ConfigEnvelope) WrapKeys(keyables []KeyableKeyTarget, sender *Privkey) error {
	if len(keyables) == 0 {
		return nil
	}
	if sender == nil {
		return errors.New("crypto: sender privkey required to wrap config keys")
	}
	for _, keyable := range keyables {
		if keyable.Pubkey == nil {
			return fmt.Errorf("crypto: keyable %q has no pubkey", keyable.Id)
		}
		if keyable.Parts == nil {
			return fmt.Errorf("crypto: keyable %q must list its readable config parts explicitly (nil is not \"all parts\")", keyable.Id)
		}
		for _, composite := range keyable.Parts {
			if key, ok := envelope.Keys[composite]; !ok || key == "" {
				return fmt.Errorf("crypto: cannot wrap missing key for config part %q", composite)
			}
		}
	}

	if envelope.WrappedKeys == nil {
		envelope.WrappedKeys = make(map[string]map[string]EncryptedData)
	}
	for _, keyable := range keyables {
		for _, composite := range keyable.Parts {
			key := envelope.Keys[composite]
			wrapped, err := sealBox([]byte(key), keyable.Pubkey, sender)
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
//
// At least one keyable target is required: rotation without re-wrapping would
// leave every reader locked out. The whole operation is staged and committed
// only on success, so an error (including a missing keyable list) leaves the
// envelope and its old wrappers untouched.
func (envelope *ConfigEnvelope) RotateKeys(composites []string, plaintexts map[string][]byte, keyables []KeyableKeyTarget, sender *Privkey) error {
	if len(keyables) == 0 {
		return errors.New("crypto: RotateKeys requires at least one keyable target (use SealConfigEnvelope for a blob-only update)")
	}
	if sender == nil {
		return errors.New("crypto: RotateKeys requires the sender privkey")
	}
	for _, keyable := range keyables {
		if keyable.Pubkey == nil {
			return fmt.Errorf("crypto: keyable %q has no pubkey", keyable.Id)
		}
		if keyable.Parts == nil {
			return fmt.Errorf("crypto: keyable %q must list its readable config parts explicitly (nil is not \"all parts\")", keyable.Id)
		}
	}

	// Stage the new keys, blobs and wrappers; commit only after every seal and
	// wrap succeeds.
	stagedKeys := make(map[string]string, len(envelope.Keys)+len(composites))
	for composite, key := range envelope.Keys {
		stagedKeys[composite] = key
	}
	stagedBlobs := make(map[string]EncryptedData, len(envelope.Blobs)+len(composites))
	for composite, blob := range envelope.Blobs {
		stagedBlobs[composite] = blob
	}
	rotated := make(map[string]bool, len(composites))
	for _, composite := range composites {
		plaintext, ok := plaintexts[composite]
		if !ok {
			return fmt.Errorf("crypto: missing plaintext for rotated config part %q", composite)
		}
		key, err := GenerateSymmetricKey()
		if err != nil {
			return err
		}
		blob, err := sealSymmetric(plaintext, []byte(key))
		if err != nil {
			return err
		}
		stagedKeys[composite] = key
		stagedBlobs[composite] = *blob
		rotated[composite] = true
	}

	for _, keyable := range keyables {
		for _, composite := range keyable.Parts {
			if _, ok := stagedKeys[composite]; !ok {
				return fmt.Errorf("crypto: cannot wrap missing key for config part %q", composite)
			}
		}
	}

	staged := &ConfigEnvelope{
		Keys:        stagedKeys,
		Blobs:       stagedBlobs,
		WrappedKeys: make(map[string]map[string]EncryptedData),
	}
	for keyableId, byPart := range envelope.WrappedKeys {
		for composite, wrapped := range byPart {
			if rotated[composite] {
				continue
			}
			if staged.WrappedKeys[keyableId] == nil {
				staged.WrappedKeys[keyableId] = make(map[string]EncryptedData)
			}
			staged.WrappedKeys[keyableId][composite] = wrapped
		}
	}
	if err := staged.WrapKeys(keyables, sender); err != nil {
		return err
	}

	*envelope = *staged
	return nil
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
