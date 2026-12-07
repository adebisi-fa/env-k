// Package fetch ports the envkey fetch hot path (/fetch): the environment
// material one envkey can read, shaped as the client's fetchResult.
package fetch

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

// KeyableBlobFields is Fetch.KeyableBlobFields.
func keyableBlobFields(key *db.Object, blob *db.Object) map[string]any {
	m := map[string]any{
		"encryptedEnv":          blob.Data,
		"encryptedKey":          key.Data,
		"encryptedByPubkey":     key.Body["encryptedByPubkey"],
		"encryptedByPubkeyId":   pubkeyHash(key.Body["encryptedByPubkey"]),
		"encryptedByTrustChain": key.Body["encryptedByTrustChain"],
	}
	return m
}

func pubkeyHash(v any) string {
	raw, err := json.Marshal(v)
	if err == nil && string(raw) != "null" {
		return crypto.GetPubkeyHashRaw(raw)
	}
	return ""
}

func str(o *db.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Body[k].(string)
	return s
}

// Composite mirrors getGeneratedEnvkeyEncryptedKeyOrBlobComposite.
func Composite(o *db.Object) string {
	parts := []string{}
	for _, k := range []string{"blockId", "environmentId", "envType", "inheritsEnvironmentId"} {
		if v := str(o, k); v != "" {
			parts = append(parts, v)
		}
	}
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += "||"
		}
		out += p
	}
	return out
}

// Response mirrors getFetchResponse for the non-block paths (the block path is
// deferred with the block keyable parents).
func Response(generatedEnvkey *db.Object, keys []db.Object, blobsByComposite map[string]*db.Object) map[string]any {
	response := map[string]any{
		"type":  "fetchResult",
		"orgId": generatedEnvkey.Pkey,
	}
	for _, k := range []string{"encryptedPrivkey", "pubkey", "signedTrustedRoot", "v1Payload"} {
		if v, ok := generatedEnvkey.Body[k]; ok {
			response[k] = v
		}
	}

	// the primary env: the first non-block envType=env key with a blob
	for i := range keys {
		key := &keys[i]
		if str(key, "blockId") != "" || str(key, "envType") != "env" {
			continue
		}
		if blob := blobsByComposite[Composite(key)]; blob != nil {
			response["env"] = map[string]any{
				"encryptedEnv":          blob.Data,
				"encryptedKey":          key.Data,
				"encryptedByPubkey":     key.Body["encryptedByPubkey"],
				"encryptedByPubkeyId":   pubkeyHash(key.Body["encryptedByPubkey"]),
				"encryptedByTrustChain": key.Body["encryptedByTrustChain"],
			}
		}
		break
	}

	for i := range keys {
		key := &keys[i]
		if str(key, "blockId") != "" {
			continue // ponytail: block path with the block keyable parents
		}
		blob := blobsByComposite[Composite(key)]
		if blob == nil {
			continue
		}
		switch str(key, "envType") {
		case "localOverrides":
			response["locals"] = keyableBlobFields(key, blob)
		case "subEnv":
			response["subEnv"] = keyableBlobFields(key, blob)
		case "inheritanceOverrides":
			overrides, _ := response["inheritanceOverrides"].(map[string]any)
			if overrides == nil {
				overrides = map[string]any{}
				response["inheritanceOverrides"] = overrides
			}
			overrides[str(key, "inheritsEnvironmentId")] = keyableBlobFields(key, blob)
		}
	}
	return response
}
