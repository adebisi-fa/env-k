package server

// Key wrapping for grant actions (task 7.3b). Given the key-set diff between
// the current graph and a proposed grant, box-seal each affected config part
// key from the acting user's privkey to the recipient's pubkey — the Go port
// of encryptedKeyParamsForKeySet (core_process/src/lib/envs/key_set.ts) plus
// the trust-chain signature for keyable parents.

import (
	"errors"
	"fmt"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// wrapConfigKey box-seals one config key for a recipient pubkey. required
// controls the empty-key case: inheritance override keys must exist, while
// optional parts (optimized empty environments) may legitimately have none.
func wrapConfigKey(keys map[string]any, path []string, key string, pubkeyRaw any, privkey *crypto.Privkey, required bool) error {
	if pubkeyRaw == nil {
		return nil
	}
	if key == "" {
		if required {
			return fmt.Errorf("missing config key for %s", strings.Join(path, "."))
		}
		return nil
	}
	pubkey, err := decodePubkey(pubkeyRaw)
	if err != nil {
		return err
	}
	encrypted, err := crypto.Encrypt([]byte(key), pubkey, privkey)
	if err != nil {
		return err
	}
	coreproc.SetPath(keys, path, map[string]any{"data": encrypted.Data, "nonce": encrypted.Nonce})
	return nil
}

// configComposite is getUserEncryptedKeyOrBlobComposite:
// [environmentId, envPart ?? "env", inheritsEnvironmentId].filter(Boolean).
func configComposite(environmentID, envPart, inheritsEnvironmentID string) string {
	if envPart == "" {
		envPart = "env"
	}
	out := environmentID
	if envPart != "" {
		out += "||" + envPart
	}
	if inheritsEnvironmentID != "" {
		out += "||" + inheritsEnvironmentID
	}
	return out
}

func (s *stateStore) configKey(accountID, composite string) string {
	if entry := s.envEntry(accountID, composite); entry != nil {
		return asString(entry["key"])
	}
	return ""
}

func (s *stateStore) changesetKey(accountID, environmentID string) string {
	return asString(asMap(asMap(s.accountState(accountID)["changesets"])[environmentID])["key"])
}

// userTrustChain mirrors getTrustChain: walk from a device/cli user to the
// trusted root, assembling the UserTrustChain the server verifies when keys
// are wrapped for keyable parents.
func (s *stateStore) userTrustChain(accountID, authID string) (*crypto.TrustChain, error) {
	acct := s.accountStates[accountID]
	trustedRoot := asMap(acct["trustedRoot"])
	if len(trustedRoot) == 0 {
		return nil, errors.New("Verified trustedUserPubkeys required.")
	}
	trustedSession := asMap(acct["trustedSessionPubkeys"])
	graph := s.graph(accountID)

	chain := &crypto.TrustChain{}
	checked := map[string]bool{}
	currentKeyableID := authID
	current := asMap(graph[authID])
	if current == nil {
		return nil, errors.New("auth keyable not found")
	}
	currentPubkeyID, err := rawPubkeyHash(current["pubkey"])
	if err != nil {
		return nil, err
	}

	for {
		if checked[currentPubkeyID] {
			return nil, errors.New("Circular trust chain. Couldn't find trusted root pubkey.")
		}
		checked[currentPubkeyID] = true
		if trusted, ok := trustedRoot[currentPubkeyID]; ok && trusted != nil {
			return chain, nil
		}
		if trustedSession[currentPubkeyID] == nil {
			return nil, errors.New("Trusted pubkey chain broken.")
		}
		inviter := asMap(graph[currentKeyableID])
		if inviter == nil || inviter["pubkey"] == nil {
			return nil, errors.New("Trusted inviter not found. Chain broken.")
		}

		switch asString(inviter["type"]) {
		case "cliUser":
			signedBy := asMap(graph[asString(inviter["signedById"])])
			if signedBy == nil {
				return nil, errors.New("Trusted inviter not found. Chain broken.")
			}
			signedByPubkeyID, err := rawPubkeyHash(signedBy["pubkey"])
			if err != nil {
				return nil, err
			}
			pubkey, err := decodePubkey(inviter["pubkey"])
			if err != nil {
				return nil, err
			}
			chain.Entries = append(chain.Entries, crypto.TrustEntry{
				PubkeyID: currentPubkeyID,
				Trusted: crypto.TrustedPubkey{
					Type: "cliUser", Pubkey: pubkey, SignedByID: signedByPubkeyID,
				},
			})
			currentKeyableID = asString(inviter["signedById"])
			currentPubkeyID = signedByPubkeyID
		case "orgUserDevice":
			if asString(inviter["approvedByType"]) == "creator" {
				return nil, errors.New("Trusted pubkey chain broken.")
			}
			intermediateID := ""
			switch asString(inviter["approvedByType"]) {
			case "invite":
				intermediateID = asString(inviter["inviteId"])
			case "deviceGrant":
				intermediateID = asString(inviter["deviceGrantId"])
			case "recoveryKey":
				intermediateID = asString(inviter["recoveryKeyId"])
			}
			intermediate := asMap(graph[intermediateID])
			if intermediate == nil {
				return nil, errors.New("Trusted inviter not found. Chain broken.")
			}
			signedByID := asString(intermediate["signedById"])
			signedBy := asMap(graph[signedByID])
			if signedBy == nil {
				return nil, errors.New("Trusted inviter not found. Chain broken.")
			}
			signedByPubkeyID, err := rawPubkeyHash(signedBy["pubkey"])
			if err != nil {
				return nil, err
			}
			devicePubkey, err := decodePubkey(inviter["pubkey"])
			if err != nil {
				return nil, err
			}
			intermediatePubkey, err := decodePubkey(intermediate["pubkey"])
			if err != nil {
				return nil, err
			}
			chain.Entries = append(chain.Entries, crypto.TrustEntry{
				PubkeyID: currentPubkeyID,
				Trusted: crypto.TrustedPubkey{
					Type: "orgUserDevice", Pubkey: devicePubkey,
					InvitePubkey: intermediatePubkey, SignedByID: signedByPubkeyID,
				},
			})
			currentKeyableID = signedByID
			currentPubkeyID = signedByPubkeyID
		default:
			return nil, errors.New("Trusted inviter not found. Chain broken.")
		}
	}
}

// encryptedKeyParamsForKeySet mirrors encryptedKeyParamsForKeySet: wrap each
// key-set entry's config key for its target keyable and return EnvParams.
// rawGraph is the graph the recipient pubkeys are read from — the current
// graph for grant actions, the proposed graph for GENERATE_KEY (whose
// generatedEnvkey does not exist yet).
func (s *stateStore) encryptedKeyParamsForKeySet(accountID string, rawGraph map[string]any, graph coreproc.Graph, toSet map[string]any) (map[string]any, error) {
	privkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return nil, err
	}
	keys := map[string]any{}

	wrap := func(path []string, key string, pubkeyRaw any) error {
		return wrapConfigKey(keys, path, key, pubkeyRaw, privkey, false)
	}

	for userID, devicesRaw := range asMap(toSet["users"]) {
		for deviceID, parentsRaw := range asMap(devicesRaw) {
			var pubkeyRaw any
			if deviceID == "cli" {
				pubkeyRaw = asMap(rawGraph[userID])["pubkey"]
				if err := s.verifyOrgKeyable(accountID, userID); err != nil {
					return nil, err
				}
			} else {
				pubkeyRaw = asMap(rawGraph[deviceID])["pubkey"]
				if err := s.verifyOrgKeyable(accountID, deviceID); err != nil {
					return nil, err
				}
			}
			for envParentID, parentRaw := range asMap(parentsRaw) {
				parent := asMap(parentRaw)
				for envID, envRaw := range asMap(parent["environments"]) {
					parts := asMap(envRaw)
					base := []string{"users", userID, deviceID, envParentID, "environments", envID}
					if parts["env"] != nil {
						if err := wrap(append(base, "env"), s.configKey(accountID, configComposite(envID, "env", "")), pubkeyRaw); err != nil {
							return nil, err
						}
					}
					if parts["meta"] != nil {
						if err := wrap(append(base, "meta"), s.configKey(accountID, configComposite(envID, "meta", "")), pubkeyRaw); err != nil {
							return nil, err
						}
					}
					if parts["inherits"] != nil {
						if err := wrap(append(base, "inherits"), s.configKey(accountID, configComposite(envID, "inherits", "")), pubkeyRaw); err != nil {
							return nil, err
						}
					}
					if parts["changesets"] != nil {
						if err := wrap(append(base, "changesets"), s.changesetKey(accountID, envID), pubkeyRaw); err != nil {
							return nil, err
						}
					}
					for _, inheritsRaw := range asSlice(parts["inheritanceOverrides"]) {
						inheritsID := asString(inheritsRaw)
						if err := wrap(append(base, "inheritanceOverrides", inheritsID),
							s.configKey(accountID, configComposite(envID, "env", inheritsID)), pubkeyRaw); err != nil {
							return nil, err
						}
					}
				}
				for localsUserID, localsRaw := range asMap(parent["locals"]) {
					localsID := envParentID + "|" + localsUserID
					parts := asMap(localsRaw)
					base := []string{"users", userID, deviceID, envParentID, "locals", localsUserID}
					if parts["env"] != nil {
						if err := wrap(append(base, "env"), s.configKey(accountID, configComposite(localsID, "env", "")), pubkeyRaw); err != nil {
							return nil, err
						}
					}
					if parts["meta"] != nil {
						if err := wrap(append(base, "meta"), s.configKey(accountID, configComposite(localsID, "meta", "")), pubkeyRaw); err != nil {
							return nil, err
						}
					}
					if parts["changesets"] != nil {
						if err := wrap(append(base, "changesets"), s.changesetKey(accountID, localsID), pubkeyRaw); err != nil {
							return nil, err
						}
					}
				}
			}
		}
	}

	wrapKeyable := func(parts map[string]any, keyableParent, generatedEnvkey map[string]any, base []string, environmentID string) error {
		pubkeyRaw := generatedEnvkey["pubkey"]
		env := asMap(rawGraph[asString(keyableParent["environmentId"])])
		if env != nil {
			if parts["env"] != nil {
				id := asString(env["id"])
				if truthy(env["isSub"]) {
					id = asString(env["parentEnvironmentId"])
				}
				if err := wrap(append(base, "env", "data"), s.configKey(accountID, configComposite(id, "env", "")), pubkeyRaw); err != nil {
					return err
				}
			}
			if parts["subEnv"] != nil {
				if err := wrap(append(base, "subEnv", "data"), s.configKey(accountID, configComposite(asString(env["id"]), "env", "")), pubkeyRaw); err != nil {
					return err
				}
			}
		}
		if parts["localOverrides"] != nil && asString(keyableParent["type"]) == "localKey" {
			localsID := asString(keyableParent["appId"]) + "|" + asString(keyableParent["userId"])
			if err := wrap(append(base, "localOverrides", "data"), s.configKey(accountID, configComposite(localsID, "env", "")), pubkeyRaw); err != nil {
				return err
			}
		}
		inheritsEnvID := environmentID
		for _, inheritsRaw := range asSlice(parts["inheritanceOverrides"]) {
			inheritsID := asString(inheritsRaw)
			if err := wrap(append(base, "inheritanceOverrides", inheritsID, "data"),
				s.configKey(accountID, configComposite(inheritsEnvID, "env", inheritsID)), pubkeyRaw); err != nil {
				return err
			}
		}
		return nil
	}

	for keyableParentID, envkeysRaw := range asMap(toSet["keyableParents"]) {
		keyableParent := asMap(rawGraph[keyableParentID])
		if keyableParent == nil {
			continue
		}
		if err := s.verifyKeyableParentTarget(accountID, rawGraph, keyableParentID); err != nil {
			return nil, err
		}
		for generatedEnvkeyID, partsRaw := range asMap(envkeysRaw) {
			generatedEnvkey := asMap(rawGraph[generatedEnvkeyID])
			if generatedEnvkey == nil {
				continue
			}
			base := []string{"keyableParents", keyableParentID, generatedEnvkeyID}
			if err := wrapKeyable(asMap(partsRaw), keyableParent, generatedEnvkey, base, asString(keyableParent["environmentId"])); err != nil {
				return nil, err
			}
		}
	}

	for blockID, keyablesRaw := range asMap(toSet["blockKeyableParents"]) {
		for keyableParentID, envkeysRaw := range asMap(keyablesRaw) {
			keyableParent := asMap(rawGraph[keyableParentID])
			if keyableParent == nil {
				continue
			}
			if err := s.verifyKeyableParentTarget(accountID, rawGraph, keyableParentID); err != nil {
				return nil, err
			}
			blockEnvs := graph.ConnectedBlockEnvironmentsForApp(
				asString(keyableParent["appId"]), blockID, asString(keyableParent["environmentId"]), "")
			var blockEnv map[string]any
			if len(blockEnvs) > 0 {
				blockEnv = asMap(rawGraph[blockEnvs[0].ID])
			}
			for generatedEnvkeyID, partsRaw := range asMap(envkeysRaw) {
				generatedEnvkey := asMap(rawGraph[generatedEnvkeyID])
				if generatedEnvkey == nil {
					continue
				}
				base := []string{"blockKeyableParents", blockID, keyableParentID, generatedEnvkeyID}
				parts := asMap(partsRaw)
				pubkeyRaw := generatedEnvkey["pubkey"]
				if blockEnv != nil {
					if parts["env"] != nil {
						id := asString(blockEnv["id"])
						if truthy(blockEnv["isSub"]) {
							id = asString(blockEnv["parentEnvironmentId"])
						}
						if err := wrap(append(base, "env", "data"), s.configKey(accountID, configComposite(id, "env", "")), pubkeyRaw); err != nil {
							return nil, err
						}
					}
					if parts["subEnv"] != nil && truthy(blockEnv["isSub"]) {
						if err := wrap(append(base, "subEnv", "data"), s.configKey(accountID, configComposite(asString(blockEnv["id"]), "env", "")), pubkeyRaw); err != nil {
							return nil, err
						}
					}
				}
				if parts["localOverrides"] != nil && asString(keyableParent["type"]) == "localKey" {
					localsID := blockID + "|" + asString(keyableParent["userId"])
					if err := wrap(append(base, "localOverrides", "data"), s.configKey(accountID, configComposite(localsID, "env", "")), pubkeyRaw); err != nil {
						return nil, err
					}
				}
				if blockEnv != nil {
					for _, inheritsRaw := range asSlice(parts["inheritanceOverrides"]) {
						inheritsID := asString(inheritsRaw)
						if err := wrap(append(base, "inheritanceOverrides", inheritsID, "data"),
							s.configKey(accountID, configComposite(asString(blockEnv["id"]), "env", inheritsID)), pubkeyRaw); err != nil {
							return nil, err
						}
					}
				}
			}
		}
	}

	envParams := map[string]any{"keys": keys, "blobs": map[string]any{}}
	hasKeyables := len(asMap(toSet["keyableParents"]))+len(asMap(toSet["blockKeyableParents"])) > 0
	if hasKeyables {
		auth := s.lookupAuth(accountID)
		authID := ""
		if asString(auth["type"]) == "clientUserAuth" {
			authID = asString(auth["deviceId"])
		} else {
			authID = asString(auth["userId"])
		}
		chain, err := s.userTrustChain(accountID, authID)
		if err != nil {
			return nil, err
		}
		signed, err := crypto.SignUpdateEnvsTrustChain(chain, privkey)
		if err != nil {
			return nil, err
		}
		envParams["encryptedByTrustChain"] = map[string]any{"data": signed.Data}
	}
	return envParams, nil
}

// hasGeneratedEnvkey reports whether the account graph has an active
// generatedEnvkey for a keyable parent.
func (s *stateStore) hasGeneratedEnvkey(accountID, keyableParentID string) bool {
	for _, raw := range s.graph(accountID) {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == "generatedEnvkey" &&
			asString(obj["keyableParentId"]) == keyableParentID && obj["deletedAt"] == nil {
			return true
		}
	}
	return false
}

// activeGeneratedEnvkeyInRaw finds the active generatedEnvkey for a keyable
// parent in a raw graph (the proposed graph during GENERATE_KEY).
func activeGeneratedEnvkeyInRaw(rawGraph map[string]any, keyableParentID string) map[string]any {
	for _, raw := range rawGraph {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == "generatedEnvkey" &&
			asString(obj["keyableParentId"]) == keyableParentID &&
			!jsTruthy(obj["deletedAt"]) {
			return obj
		}
	}
	return nil
}

// verifyKeyableParentTarget mirrors key_set's verifyOrgKeyable for keyable
// parents: with an established generated envkey use the account graph; for a
// generated envkey proposed in this request (GENERATE_KEY) verify its pubkey
// signature and that its signer is already trusted.
func (s *stateStore) verifyKeyableParentTarget(accountID string, rawGraph map[string]any, keyableParentID string) error {
	if s.hasGeneratedEnvkey(accountID, keyableParentID) {
		return s.verifyOrgKeyable(accountID, keyableParentID)
	}
	ge := activeGeneratedEnvkeyInRaw(rawGraph, keyableParentID)
	if ge == nil {
		return errors.New("No envkey generated for keyableParent.")
	}
	pubkey, err := decodePubkey(ge["pubkey"])
	if err != nil {
		return err
	}
	signedByID := asString(ge["signedById"])
	signer := asMap(rawGraph[signedByID])
	if signer == nil {
		return errors.New("generatedEnvkey signer not found")
	}
	signerPubkey, err := decodePubkey(signer["pubkey"])
	if err != nil {
		return err
	}
	if err := crypto.VerifyPubkeySignature(pubkey, signerPubkey); err != nil {
		return err
	}
	signerHash, err := rawPubkeyHash(signer["pubkey"])
	if err != nil {
		return err
	}
	acct := s.accountStates[accountID]
	if trusted, ok := asMap(acct["trustedRoot"])[signerHash]; ok && trusted != nil {
		return nil
	}
	if trusted, ok := asMap(acct["trustedSessionPubkeys"])[signerHash]; ok && trusted != nil {
		return nil
	}
	return errors.New("generatedEnvkey signer is not trusted")
}
