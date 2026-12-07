// Package fetch ports the envkey fetch hot path (/fetch): the environment
// material one envkey can read, shaped as the client's fetchResult.
package fetch

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/envkey/envkey/public/app/server-go/internal/api"

	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/logs"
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
func Response(generatedEnvkey *db.Object, keys []db.Object,
	blobsByComposite map[string]*db.Object, rootPubkeyReplacements []db.Object) map[string]any {
	response := map[string]any{
		"type":  "fetchResult",
		"orgId": generatedEnvkey.Pkey,
	}
	var replacements []map[string]any
	for i := range rootPubkeyReplacements {
		r := &rootPubkeyReplacements[i]
		processed, _ := r.Body["processedAtById"].(map[string]any)
		if r.DeletedAt != nil || processed[str(generatedEnvkey, "id")] != false {
			continue
		}
		entry := map[string]any{"id": str(r, "id")}
		for _, k := range []string{"replacingPubkeyId", "replacingPubkey", "signedReplacingTrustChain"} {
			if v, ok := r.Body[k]; ok {
				entry[k] = v
			}
		}
		replacements = append(replacements, entry)
	}
	if len(replacements) > 0 {
		response["rootPubkeyReplacements"] = replacements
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

	// block entries: one response block per blockId, sorted by orderIndex
	type blockResp struct {
		id   string
		ord  int64
		body map[string]any
	}
	var blocks []*blockResp
	blockByID := map[string]*blockResp{}
	blockOf := func(id string, order int64) *blockResp {
		if b, ok := blockByID[id]; ok {
			return b
		}
		b := &blockResp{id: id, ord: order, body: map[string]any{}}
		blockByID[id] = b
		blocks = append(blocks, b)
		return b
	}

	for i := range keys {
		key := &keys[i]
		if blockID := str(key, "blockId"); blockID != "" {
			blob := blobsByComposite[Composite(key)]
			if blob == nil {
				continue
			}
			var order int64
			if key.OrderIndex != nil {
				order = *key.OrderIndex
			} else {
				switch v := key.Body["orderIndex"].(type) {
				case float64:
					order = int64(v)
				case int64:
					order = v
				}
			}
			b := blockOf(blockID, order)
			switch str(key, "envType") {
			case "env":
				b.body["env"] = keyableBlobFields(key, blob)
			case "localOverrides":
				b.body["locals"] = keyableBlobFields(key, blob)
			case "subEnv":
				b.body["subEnv"] = keyableBlobFields(key, blob)
			case "inheritanceOverrides":
				overrides, _ := b.body["inheritanceOverrides"].(map[string]any)
				if overrides == nil {
					overrides = map[string]any{}
					b.body["inheritanceOverrides"] = overrides
				}
				overrides[str(key, "inheritsEnvironmentId")] = keyableBlobFields(key, blob)
			}
			continue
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
	if len(blocks) > 0 {
		sort.SliceStable(blocks, func(i, j int) bool { return blocks[i].ord < blocks[j].ord })
		out := make([]map[string]any, 0, len(blocks))
		for _, b := range blocks {
			out = append(out, b.body)
		}
		response["blocks"] = out
	}
	return response
}

// CheckEnvkey handles CHECK_ENVKEY: whether an envkey id resolves to an active
// generated envkey on a live keyable parent, and which app/org it belongs to.
func CheckEnvkey(c *api.Context) (any, db.ObjectTransactionItems, error) {
	var p struct {
		EnvkeyIdPart string `json:"envkeyIdPart"`
	}
	if err := json.Unmarshal(c.Action.Payload, &p); err != nil {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid payload", 400)
	}
	if p.EnvkeyIdPart == "" || strings.Contains(p.EnvkeyIdPart, "-") {
		return nil, db.ObjectTransactionItems{}, api.Err("not found", 404)
	}
	envkey, err := db.GetDBBySecondaryIndex(c.Ctx, c.Tx, p.EnvkeyIdPart, nil, "")
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	if envkey == nil || envkey.DeletedAt != nil ||
		str(envkey, "envkeyIdPartHash") != crypto.Sha256(p.EnvkeyIdPart) {
		return nil, db.ObjectTransactionItems{}, api.Err("not found", 404)
	}
	keyableParent, err := db.GetDBBySecondaryIndex(c.Ctx, c.Tx, str(envkey, "keyableParentId"), nil, "")
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	if keyableParent == nil || keyableParent.DeletedAt != nil {
		return nil, db.ObjectTransactionItems{}, api.Err("not found", 404)
	}
	actorID, deviceID := str(keyableParent, "id"), ""
	if str(keyableParent, "type") == "localKey" {
		actorID, deviceID = str(keyableParent, "userId"), str(keyableParent, "deviceId")
	}
	extra := map[string]any{"generatedEnvkeyId": str(envkey, "id")}
	if v := c.Action.Meta.FetchServiceVersion; v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			extra["fetchServiceVersion"] = n
		}
	}
	c.LogStatements = append(c.LogStatements, logs.Statements(logs.Params{
		C:            c,
		ActionType:   c.Action.Type,
		LoggableType: "checkEnvkeyAction", LoggableType2: "authAction",
		ResponseType: "checkResult", OrgID: envkey.Pkey,
		ActorID: actorID, DeviceID: deviceID,
		TargetIDs: []string{str(envkey, "appId")},
		Extra:     extra,
	})...)
	return map[string]any{
		"type":  "checkResult",
		"appId": str(envkey, "appId"),
		"orgId": envkey.Pkey,
	}, db.ObjectTransactionItems{}, nil
}
