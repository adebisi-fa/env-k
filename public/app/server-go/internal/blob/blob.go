// Package blob resolves the encrypted env/changeset keys and blobs that ride
// on session, device-grant and FETCH_ENVS responses. The server never reads
// plaintext: it queries the encrypted rows by scope and hands them to the
// client, which decrypts with its own graph keys.
package blob

import (
	"encoding/json"
	"strings"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
)

// Scope is the read-path subset of Blob.ScopeParams. The scopes built by
// getHandlerEnvsResponse carry only blobType + envParentId (+ createdAfter for
// changesets), and the all-branch scope is just the blobType.
type Scope struct {
	BlobType     string
	EnvParentId  string
	CreatedAfter int64 // 0 = unset
}

// Skey mirrors getSkey for these scopes.
func (s Scope) Skey() string {
	if s.EnvParentId == "" {
		return s.BlobType
	}
	return s.BlobType + "|" + s.EnvParentId
}

func UserEncryptedKeyPkey(orgID, userID, deviceID string) string {
	return "encryptedKeys|" + orgID + "|" + userID + "|" + deviceID
}

func EncryptedBlobPkey(orgID string) string { return "encryptedBlobs|" + orgID }

// Composite mirrors getUserEncryptedKeyOrBlobComposite.
func Composite(environmentID, envPart, inheritsEnvironmentID string) string {
	if envPart == "" {
		envPart = "env"
	}
	parts := []string{environmentID, envPart}
	if inheritsEnvironmentID != "" {
		parts = append(parts, inheritsEnvironmentID)
	}
	return strings.Join(parts, "||")
}

func compositeOf(o *db.Object) string {
	s, _ := o.Body["environmentId"].(string)
	p, _ := o.Body["envPart"].(string)
	i, _ := o.Body["inheritsEnvironmentId"].(string)
	return Composite(s, p, i)
}

// Entry mirrors the query row shape the response carries: every body field plus
// the non-null row columns (pkey/skey are dropped by the TS response).
func Entry(o *db.Object) map[string]any {
	m := make(map[string]any, len(o.Body)+6)
	for k, v := range o.Body {
		m[k] = v
	}
	m["createdAt"] = o.CreatedAt
	m["updatedAt"] = o.UpdatedAt
	if o.DeletedAt != nil {
		m["deletedAt"] = *o.DeletedAt
	} else if o.FromDB {
		m["deletedAt"] = int64(0)
	}
	if o.OrderIndex != nil {
		m["orderIndex"] = *o.OrderIndex
	}
	if o.SecondaryIndex != nil {
		m["secondaryIndex"] = *o.SecondaryIndex
	}
	if o.TertiaryIndex != nil {
		m["tertiaryIndex"] = *o.TertiaryIndex
	}
	if len(o.Data) > 0 {
		var d any
		if err := json.Unmarshal(o.Data, &d); err == nil {
			m["data"] = d
		}
	}
	return m
}

// HandlerEnvs is the handler result that asks for env or changeset blobs:
// either everything the caller can see (All) or an explicit scope list.
type HandlerEnvs struct {
	All          bool
	Scopes       []Scope
	KeysOnly     bool
	CreatedAfter int64 // changesets all-branch only
}

// Response is the resolved key/blob maps.
type Response struct {
	EnvKeys  map[string]map[string]any // composite -> key entry
	EnvBlobs map[string]map[string]any // composite -> blob entry
	CsKeys   map[string]map[string]any // environmentId -> key entry
	CsBlobs  map[string][]map[string]any
}

// Resolver resolves blobs for one caller against one (already updated) org
// graph. DeviceID is the auth context's device: the real device for token
// auth, the invite/grant/recovery-key id otherwise.
type Resolver struct {
	C         *api.Context
	G         map[string]*db.Object
	UserGraph map[string]map[string]any
	OrgID     string
	UserID    string
	DeviceID  string
}

func (r *Resolver) queryKeys(scopes []Scope, sortByCreatedAt bool) ([]db.Object, error) {
	if len(scopes) == 0 {
		return nil, nil
	}
	pws := make([]db.PkeyScope, 0, len(scopes))
	keyPkey := UserEncryptedKeyPkey(r.OrgID, r.UserID, r.DeviceID)
	for _, s := range scopes {
		pws = append(pws, db.PkeyScope{Pkey: keyPkey, Scope: s.Skey()})
	}
	q := db.QueryParams{PkeysWithScopes: pws}
	if sortByCreatedAt {
		q.SortBy = "createdAt"
	}
	return db.Query(r.C.Ctx, r.C.Tx, q)
}

func (r *Resolver) queryBlobs(scopes []Scope, createdAfter int64, sortByCreatedAt bool) ([]db.Object, error) {
	if len(scopes) == 0 {
		return nil, nil
	}
	pws := make([]db.PkeyScope, 0, len(scopes))
	blobPkey := EncryptedBlobPkey(r.OrgID)
	for _, s := range scopes {
		pws = append(pws, db.PkeyScope{Pkey: blobPkey, Scope: s.Skey()})
	}
	q := db.QueryParams{PkeysWithScopes: pws}
	if createdAfter > 0 {
		q.CreatedAfter = &createdAfter
	}
	if sortByCreatedAt {
		q.SortBy = "createdAt"
	}
	return db.Query(r.C.Ctx, r.C.Tx, q)
}

// filterOrphaned mirrors filterOrphanedUserEncryptedKeys: keys whose env parent,
// environment (or locals user), or inherited environment no longer exist in the
// graph are dropped.
func filterOrphaned(g map[string]*db.Object, rows []db.Object) []db.Object {
	out := make([]db.Object, 0, len(rows))
	for i := range rows {
		o := rows[i]
		if envParentID, _ := o.Body["envParentId"].(string); envParentID != "" && g[envParentID] == nil {
			continue
		}
		if environmentID, _ := o.Body["environmentId"].(string); environmentID != "" {
			split := strings.Split(environmentID, "|")
			if len(split) > 1 {
				if g[split[1]] == nil {
					continue
				}
			} else if g[environmentID] == nil {
				continue
			}
		}
		if inh, _ := o.Body["inheritsEnvironmentId"].(string); inh != "" && g[inh] == nil {
			continue
		}
		out = append(out, o)
	}
	return out
}

// EnvKeys queries env-typed encrypted keys for the scopes, indexed by composite.
func (r *Resolver) EnvKeys(scopes []Scope) (map[string]map[string]any, error) {
	rows, err := r.queryKeys(scopes, false)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]any{}
	for _, o := range filterOrphaned(r.G, rows) {
		out[compositeOf(&o)] = Entry(&o)
	}
	return out, nil
}

// EnvBlobs queries env-typed encrypted blobs for the scopes, indexed by
// composite. No orphan filter (the TS doesn't run one on blobs).
func (r *Resolver) EnvBlobs(scopes []Scope) (map[string]map[string]any, error) {
	rows, err := r.queryBlobs(scopes, 0, false)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]any{}
	for i := range rows {
		o := rows[i]
		out[compositeOf(&o)] = Entry(&o)
	}
	return out, nil
}

// ChangesetKeys queries changeset-typed keys, indexed by environmentId, sorted
// by createdAt (the TS getChangesetEncryptedKeys ignores createdAfter). Every
// incoming scope is forced to blobType "changeset", as the TS does — callers
// reuse env-built scopes.
func (r *Resolver) ChangesetKeys(scopes []Scope) (map[string]map[string]any, error) {
	cs := make([]Scope, len(scopes))
	for i, s := range scopes {
		s.BlobType = "changeset"
		cs[i] = s
	}
	rows, err := r.queryKeys(cs, true)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]any{}
	for _, o := range filterOrphaned(r.G, rows) {
		if environmentID, _ := o.Body["environmentId"].(string); environmentID != "" {
			out[environmentID] = Entry(&o)
		}
	}
	return out, nil
}

// ChangesetBlobs queries changeset-typed blobs grouped by environmentId,
// filtered by the min scope createdAfter and ordered by createdAt.
func (r *Resolver) ChangesetBlobs(scopes []Scope, createdAfter int64) (map[string][]map[string]any, error) {
	if createdAfter == 0 {
		for _, s := range scopes {
			if s.CreatedAfter > 0 && (createdAfter == 0 || s.CreatedAfter < createdAfter) {
				createdAfter = s.CreatedAfter
			}
		}
	}
	rows, err := r.queryBlobs(scopes, createdAfter, true)
	if err != nil {
		return nil, err
	}
	out := map[string][]map[string]any{}
	for i := range rows {
		o := rows[i]
		if environmentID, _ := o.Body["environmentId"].(string); environmentID != "" {
			out[environmentID] = append(out[environmentID], Entry(&o))
		}
	}
	return out, nil
}

// Resolve mirrors the envsAndOrChangesets block of handler.ts, quirks
// included: the env-scopes branch also fetches changeset keys for the same
// env parents, and the changesets all-branch reuses the keys the envs
// all-branch already fetched.
func (r *Resolver) Resolve(envs, changesets *HandlerEnvs) (*Response, error) {
	res := &Response{
		EnvKeys:  map[string]map[string]any{},
		EnvBlobs: map[string]map[string]any{},
		CsKeys:   map[string]map[string]any{},
		CsBlobs:  map[string][]map[string]any{},
	}
	var err error

	if envs != nil {
		if envs.All {
			if res.EnvKeys, err = r.EnvKeys([]Scope{{BlobType: "env"}}); err != nil {
				return nil, err
			}
			if res.CsKeys, err = r.ChangesetKeys([]Scope{{BlobType: "changeset"}}); err != nil {
				return nil, err
			}
			if !envs.KeysOnly {
				var sc []Scope
				for id, obj := range r.UserGraph {
					if t, _ := obj["type"].(string); t == "app" || t == "block" {
						sc = append(sc, Scope{BlobType: "env", EnvParentId: id})
					}
				}
				if res.EnvBlobs, err = r.EnvBlobs(sc); err != nil {
					return nil, err
				}
			}
		} else {
			if res.EnvKeys, err = r.EnvKeys(envs.Scopes); err != nil {
				return nil, err
			}
			if res.CsKeys, err = r.ChangesetKeys(envs.Scopes); err != nil {
				return nil, err
			}
			if !envs.KeysOnly {
				if res.EnvBlobs, err = r.EnvBlobs(envs.Scopes); err != nil {
					return nil, err
				}
			}
		}
		res.EnvBlobs = r.filterEnvBlobs(res.EnvBlobs, res.EnvKeys)
		if !envs.KeysOnly {
			kept := map[string]map[string]any{}
			for k, v := range res.EnvKeys {
				if _, ok := res.EnvBlobs[k]; ok {
					kept[k] = v
				}
			}
			res.EnvKeys = kept
		}
	}

	if changesets != nil {
		if changesets.All {
			if envs == nil || !envs.All {
				if res.CsKeys, err = r.ChangesetKeys([]Scope{{BlobType: "changeset"}}); err != nil {
					return nil, err
				}
			}
			if !changesets.KeysOnly {
				if res.CsBlobs, err = r.ChangesetBlobs([]Scope{{BlobType: "changeset"}}, changesets.CreatedAfter); err != nil {
					return nil, err
				}
			}
		} else {
			if res.CsKeys, err = r.ChangesetKeys(changesets.Scopes); err != nil {
				return nil, err
			}
			if !changesets.KeysOnly {
				if res.CsBlobs, err = r.ChangesetBlobs(changesets.Scopes, 0); err != nil {
					return nil, err
				}
			}
		}
	}

	return res, nil
}

// filterEnvBlobs mirrors the handler.ts pickBy: a blob survives when a key was
// returned for the same composite (or the blob is empty, nonce == "") and the
// caller has the matching environment permission — or, for locals, can read
// that user's locals.
func (r *Resolver) filterEnvBlobs(blobs, keys map[string]map[string]any) map[string]map[string]any {
	gc := graph.NewCtx(r.G)
	out := map[string]map[string]any{}
	for k, v := range blobs {
		if _, hasKey := keys[k]; !hasKey && !nonceEmpty(v) {
			continue
		}
		environmentID, envPart := k, "env"
		if parts := strings.Split(k, "||"); len(parts) > 1 {
			environmentID, envPart = parts[0], parts[1]
		}
		if environmentID == "" {
			continue
		}
		if env := r.G[environmentID]; env != nil {
			perms := gc.EnvironmentPermissions(environmentID, r.UserID)
			switch envPart {
			case "env":
				if perms["read"] {
					out[k] = v
				}
			case "meta":
				if perms["read_meta"] {
					out[k] = v
				}
			case "inherits":
				if perms["read_inherits"] {
					out[k] = v
				}
			}
			continue
		}
		parts := strings.SplitN(environmentID, "|", 2)
		if len(parts) == 2 && gc.CanReadLocals(r.UserID, parts[0], parts[1]) {
			out[k] = v
		}
	}
	return out
}

func nonceEmpty(entry map[string]any) bool {
	data, _ := entry["data"].(map[string]any)
	nonce, _ := data["nonce"].(string)
	return nonce == ""
}
