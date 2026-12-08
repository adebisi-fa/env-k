package blob

import (
	"encoding/json"
	"strings"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

// KeyParams is the shared scope description for a user encrypted key or an
// encrypted blob (Blob.UserEncryptedKeyParams / EncryptedBlobParams). Empty
// EnvType / EnvPart / InheritsEnvironmentId mean "not in params", which the TS
// checks with `in` and which changes both skey and secondaryIndex.
type KeyParams struct {
	UserId                string
	DeviceId              string
	EnvParentId           string
	EnvironmentId         string
	BlobType              string // env | changeset
	EnvType               string // env | subEnv | localOverrides | inheritanceOverrides
	EnvPart               string // env | meta | inherits
	InheritsEnvironmentId string
	Id                    string // changeset id
}

// Skey mirrors getSkey/getSkeyOrScope.
func (p KeyParams) Skey() string {
	path := []string{p.BlobType}
	if p.BlobType != "" && p.EnvParentId != "" {
		path = append(path, p.EnvParentId)
		if p.BlobType == "env" {
			if p.EnvironmentId != "" {
				path = append(path, p.EnvironmentId)
				if p.EnvPart != "" {
					path = append(path, p.EnvPart)
					if p.EnvType != "" {
						path = append(path, p.EnvType)
						if p.EnvType == "inheritanceOverrides" {
							path = append(path, p.InheritsEnvironmentId)
						}
					}
				}
			}
		} else if p.EnvironmentId != "" {
			path = append(path, p.EnvironmentId)
		}
		if p.BlobType == "changeset" && p.Id != "" {
			path = append(path, p.Id)
		}
	}
	return strings.Join(path, "|")
}

// SecondaryIndex mirrors the shared secondaryIndex rule of getUserEncryptedKey
// and getEncryptedBlobKey.
func (p KeyParams) SecondaryIndex() *string {
	var si string
	switch {
	case p.EnvType == "inheritanceOverrides":
		si = "inheritanceOverrides|" + p.EnvParentId + "|" + p.InheritsEnvironmentId
	case p.EnvType == "localOverrides":
		si = "localOverrides|" + reverseParts(p.EnvironmentId)
	case p.EnvType == "" && p.BlobType == "changeset" && strings.Count(p.EnvironmentId, "|") == 1:
		si = "localOverrides|" + reverseParts(p.EnvironmentId)
	default:
		return nil
	}
	return &si
}

func reverseParts(s string) string {
	parts := strings.Split(s, "|")
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, "|")
}

// EnvUpdate is one environment's (or one locals user's) entry in keys.users /
// keys.newDevice / blobs. RawMessage fields are the client's encrypted
// {data, nonce} payloads, stored verbatim in the data column; nil means absent.
type EnvUpdate struct {
	Env                  json.RawMessage            `json:"env"`
	Meta                 json.RawMessage            `json:"meta"`
	Inherits             json.RawMessage            `json:"inherits"`
	Changesets           json.RawMessage            `json:"changesets"`
	ChangesetsById       map[string]*ChangesetEntry `json:"changesetsById"`
	InheritanceOverrides map[string]json.RawMessage `json:"inheritanceOverrides"`
}

// ChangesetEntry is one changesetsById entry.
type ChangesetEntry struct {
	Data        json.RawMessage `json:"data"`
	CreatedById string          `json:"createdById"`
	CreatedAt   *int64          `json:"createdAt"`
}

// DeviceEnvParams is keys.users[userId][deviceId][envParentId] /
// keys.newDevice[envParentId].
type DeviceEnvParams struct {
	Environments map[string]*EnvUpdate `json:"environments"`
	Locals       map[string]*EnvUpdate `json:"locals"`
}

// EnvParentBlobs is blobs[envParentId].
type EnvParentBlobs struct {
	Environments map[string]*EnvUpdate `json:"environments"`
	Locals       map[string]*EnvUpdate `json:"locals"`
}

// EncryptedDataWrapper is the client's {data: EncryptedData} envelope.
type EncryptedDataWrapper struct {
	Data json.RawMessage `json:"data"`
}

// GeneratedEnvkeyUpdate is one keys.keyableParents[envkey] entry: the env
// material encrypted for a generated envkey, by env type.
type GeneratedEnvkeyUpdate struct {
	Env                  *EncryptedDataWrapper            `json:"env"`
	InheritanceOverrides map[string]*EncryptedDataWrapper `json:"inheritanceOverrides"`
	LocalOverrides       *EncryptedDataWrapper            `json:"localOverrides"`
	SubEnv               *EncryptedDataWrapper            `json:"subEnv"`
}

// EnvKeys is the keys half of EnvParams. Users is userId → deviceId →
// envParentId → updates; NewDevice is envParentId → updates, remapped to a
// (userId, deviceId) pair per action type by the caller (invite/grant/accept
// flows).
type EnvKeys struct {
	Users     map[string]map[string]map[string]*DeviceEnvParams `json:"users"`
	NewDevice map[string]*DeviceEnvParams                       `json:"newDevice"`
	// KeyableParents is keyableParentId → generatedEnvkeyIdOrPlaceholder →
	// update. BlockKeyableParents adds a blockId level.
	KeyableParents      map[string]map[string]*GeneratedEnvkeyUpdate            `json:"keyableParents"`
	BlockKeyableParents map[string]map[string]map[string]*GeneratedEnvkeyUpdate `json:"blockKeyableParents"`
}

// EnvParams is Api.Net.EnvParams — the payload of UPDATE_ENVS and every other
// action that carries encrypted keys/blobs.
type EnvParams struct {
	Keys                  *EnvKeys                   `json:"keys"`
	Blobs                 map[string]*EnvParentBlobs `json:"blobs"`
	EncryptedByTrustChain json.RawMessage            `json:"encryptedByTrustChain"`
	UpgradeCrypto         bool                       `json:"upgradeCrypto"`
}

// userEncryptedKeyRow builds the put for one keys.users entry: scope columns
// from KeyParams, the metadata body, and the encrypted material in data.
func UserEncryptedKeyRow(orgID, encryptedByID string, p KeyParams, data json.RawMessage, now int64) db.Put {
	body := map[string]any{
		"type":          "userEncryptedKey",
		"encryptedById": encryptedByID,
		"envParentId":   p.EnvParentId,
		"environmentId": p.EnvironmentId,
		"blobType":      p.BlobType,
		"updatedAt":     now,
		"createdAt":     now,
	}
	if p.EnvType != "" {
		body["envType"] = p.EnvType
	}
	if p.EnvPart != "" {
		body["envPart"] = p.EnvPart
	}
	if p.InheritsEnvironmentId != "" {
		body["inheritsEnvironmentId"] = p.InheritsEnvironmentId
	}
	return db.Put{
		Pkey:           UserEncryptedKeyPkey(orgID, p.UserId, p.DeviceId),
		Skey:           p.Skey(),
		SecondaryIndex: p.SecondaryIndex(),
		Body:           body,
		Data:           data,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
}

// EncryptedBlobRow builds the put for one blobs entry. createdById overrides
// the created row columns (changesetsById keeps the original creation time).
func EncryptedBlobRow(orgID, encryptedByID string, p KeyParams, data json.RawMessage, now int64, createdByID string, createdAt int64, changesetID string) db.Put {
	if createdAt == 0 {
		createdAt = now
	}
	body := map[string]any{
		"type":          "encryptedBlob",
		"blobType":      p.BlobType,
		"encryptedById": encryptedByID,
		"envParentId":   p.EnvParentId,
		"environmentId": p.EnvironmentId,
		"createdAt":     createdAt,
		"updatedAt":     now,
	}
	if p.EnvType != "" {
		body["envType"] = p.EnvType
	}
	if p.EnvPart != "" {
		body["envPart"] = p.EnvPart
	}
	if p.InheritsEnvironmentId != "" {
		body["inheritsEnvironmentId"] = p.InheritsEnvironmentId
	}
	if createdByID != "" {
		body["createdById"] = createdByID
	}
	if changesetID != "" {
		body["changesetId"] = changesetID
	}
	return db.Put{
		Pkey:           EncryptedBlobPkey(orgID),
		Skey:           p.Skey(),
		SecondaryIndex: p.SecondaryIndex(),
		Body:           body,
		Data:           data,
		CreatedAt:      createdAt,
		UpdatedAt:      now,
	}
}
