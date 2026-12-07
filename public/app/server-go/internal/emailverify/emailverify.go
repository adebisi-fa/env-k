// Package emailverify ports the email-verification rows behind registration and
// sign-in (api_handlers/email_verifications.ts + auth.verifyEmailToken).
package emailverify

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

// Pkey mirrors getEmailVerificationPkey.
func Pkey(email string) string { return normalize(email) + "|verifications" }

func normalize(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

const defaultTokenExpirationMs int64 = 86400000

// Create handles CREATE_EMAIL_VERIFICATION. Community only supports sign_up here:
// sign-in verification is part of the CREATE_SESSION cluster.
func Create(c *api.Context) (any, db.ObjectTransactionItems, error) {
	var p struct {
		AuthType      string `json:"authType"`
		Email         string `json:"email"`
		CommunityAuth string `json:"communityAuth"`
	}
	if err := json.Unmarshal(c.Action.Payload, &p); err != nil {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid payload", 400)
	}
	if c.Env.CommunityAuthHash == "" || p.CommunityAuth == "" ||
		crypto.Sha256(p.CommunityAuth) != c.Env.CommunityAuthHash {
		return nil, db.ObjectTransactionItems{}, api.Err("forbidden", 401)
	}
	if p.AuthType != "sign_up" {
		return nil, db.ObjectTransactionItems{}, api.Err("unsupported authType", 400)
	}

	email := normalize(p.Email)
	token, err := crypto.SecureRandomAlphanumeric(22)
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}

	// any outstanding verification for this address is revoked
	active, err := db.Query(c.Ctx, c.Tx, db.QueryParams{Pkey: []string{Pkey(email)}})
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	var revoked []db.DbKey
	for _, ev := range active {
		revoked = append(revoked, db.DbKey{Pkey: ev.Pkey, Skey: ev.Skey})
	}

	expiration := c.Env.EmailTokenExpirationMs
	if expiration == 0 {
		expiration = defaultTokenExpirationMs
	}
	put := db.Put{
		Pkey: Pkey(email), Skey: token, CreatedAt: c.Now, UpdatedAt: c.Now,
		Body: map[string]any{
			"type": "emailVerification", "token": token, "email": email,
			"authType": p.AuthType, "expiresAt": c.Now + expiration,
		},
	}

	// ponytail: no email delivery yet — the dev/test flow reads the token back out
	// of the verification row, which is what the e2e suite does too.
	return map[string]any{"type": "success"},
		db.ObjectTransactionItems{Puts: []db.Put{put}, SoftDeleteKeys: revoked}, nil
}

// VerifyToken mirrors auth.verifyEmailToken: it returns the items that consume the
// verification, or nil when the token is missing, revoked, already used, the wrong
// type, or expired.
func VerifyToken(ctx context.Context, tx *sql.Tx, email, token, authType string, now int64) (*db.ObjectTransactionItems, error) {
	ev, err := db.GetDB(ctx, tx, db.DbKey{Pkey: Pkey(email), Skey: token}, nil, "")
	if err != nil || ev == nil {
		return nil, err
	}
	if isDeleted(ev) || has(ev, "verifiedAt") {
		return nil, nil
	}
	if bodyStr(ev, "authType") != authType {
		return nil, nil
	}
	if now >= bodyInt(ev, "expiresAt") {
		return nil, nil
	}

	updated := make(map[string]any, len(ev.Body)+2)
	for k, v := range ev.Body {
		updated[k] = v
	}
	updated["verifiedAt"] = now
	updated["deletedAt"] = now
	deletedAt := now
	items := db.ObjectTransactionItems{Updates: []db.KeyUpdate{{
		Key: db.DbKey{Pkey: ev.Pkey, Skey: ev.Skey},
		Obj: db.Put{Pkey: ev.Pkey, Skey: ev.Skey, Body: updated,
			CreatedAt: ev.CreatedAt, UpdatedAt: now, DeletedAt: &deletedAt},
	}}}
	return &items, nil
}

func bodyStr(o *db.Object, k string) string {
	s, _ := o.Body[k].(string)
	return s
}

func bodyInt(o *db.Object, k string) int64 {
	switch v := o.Body[k].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

func has(o *db.Object, k string) bool {
	v, ok := o.Body[k]
	return ok && v != nil && v != float64(0)
}

func isDeleted(o *db.Object) bool { return o.DeletedAt != nil && *o.DeletedAt > 0 }
