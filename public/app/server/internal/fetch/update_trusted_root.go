package fetch

import (
	"bytes"
	"encoding/json"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/crypto"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/trust"
)

func signingKeyOfObject(o *db.Object) string {
	if o == nil {
		return ""
	}
	var pk map[string]any
	switch v := o.Body["pubkey"].(type) {
	case map[string]any:
		pk = v
	case json.RawMessage:
		if json.Unmarshal(v, &pk) != nil {
			return ""
		}
	default:
		raw, err := json.Marshal(v)
		if err != nil || json.Unmarshal(raw, &pk) != nil {
			return ""
		}
	}
	keys, _ := pk["keys"].(map[string]any)
	s, _ := keys["signingKey"].(string)
	return s
}

func compactJSON(raw json.RawMessage) (json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, false
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, trimmed); err != nil {
		return nil, false
	}
	return json.RawMessage(buf.Bytes()), true
}

// UpdateTrustedRootPubkey handles ENVKEY_FETCH_UPDATE_TRUSTED_ROOT_PUBKEY:
// an unauthenticated generated-envkey signature verifies the update payload.
func UpdateTrustedRootPubkey(c *api.Context) (any, db.ObjectTransactionItems, error) {
	var p struct {
		EnvkeyIdPart      *string         `json:"envkeyIdPart"`
		OrgId             *string         `json:"orgId"`
		ReplacementIds    []string        `json:"replacementIds"`
		SignedTrustedRoot json.RawMessage `json:"signedTrustedRoot"`
		Signature         string          `json:"signature"`
	}
	if err := json.Unmarshal(c.Action.Payload, &p); err != nil {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid payload", 400)
	}
	envkeyIDPart, orgID := "", ""
	if p.EnvkeyIdPart != nil {
		envkeyIDPart = *p.EnvkeyIdPart
	}
	if p.OrgId != nil {
		orgID = *p.OrgId
	}
	generatedEnvkey, err := db.GetDBBySecondaryIndex(c.Ctx, c.Tx, envkeyIDPart, nil, "")
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	if generatedEnvkey == nil {
		return nil, db.ObjectTransactionItems{}, api.Err("not found", 404)
	}
	// R.props(["envkeyIdPart","orgId","replacementIds","signedTrustedRoot"], payload)
	// then JSON.stringify: missing values become null in the array.
	var signedRoot any
	if compact, ok := compactJSON(p.SignedTrustedRoot); ok {
		signedRoot = compact
	}
	var replacementIDs any
	if p.ReplacementIds != nil {
		replacementIDs = p.ReplacementIds
	}
	var envkeyIDPartValue, orgIDValue any
	if p.EnvkeyIdPart != nil {
		envkeyIDPartValue = *p.EnvkeyIdPart
	}
	if p.OrgId != nil {
		orgIDValue = *p.OrgId
	}
	signedData, err := json.Marshal([]any{envkeyIDPartValue, orgIDValue, replacementIDs, signedRoot})
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	if !crypto.VerifyDetached(string(signedData), p.Signature, signingKeyOfObject(generatedEnvkey)) {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid signature", 401)
	}
	items, err := trust.UpdateTrustedRoot(c, orgID, generatedEnvkey,
		p.ReplacementIds, p.SignedTrustedRoot, c.Now)
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	return map[string]any{"type": "success"}, items, nil
}
