// Package emailverify ports the email-verification rows behind registration and
// sign-in (api_handlers/email_verifications.ts + auth.verifyEmailToken).
package emailverify

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"strings"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/crypto"
	"github.com/envkey/envkey/public/app/server/internal/db"
	srvmail "github.com/envkey/envkey/public/app/server/internal/email"
	"github.com/envkey/envkey/public/app/server/internal/graphkey"
)

// Pkey mirrors getEmailVerificationPkey.
func Pkey(email string) string { return normalize(email) + "|verifications" }

func normalize(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

const defaultTokenExpirationMs int64 = 86400000

// Create handles CREATE_EMAIL_VERIFICATION. Community only supports sign_up here:
// sign-in verification is part of the CREATE_SESSION cluster.
func Create(c *api.Context) (any, db.ObjectTransactionItems, error) {
	var p struct {
		AuthType             string `json:"authType"`
		Email                string `json:"email"`
		CommunityAuth        string `json:"communityAuth"`
		ConfirmEmailProvider bool   `json:"confirmEmailProvider"`
	}
	if err := json.Unmarshal(c.Action.Payload, &p); err != nil {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid payload", 400)
	}
	if p.AuthType == "sign_up" &&
		(c.Env.CommunityAuthHash == "" || p.CommunityAuth == "" ||
			crypto.Sha256(p.CommunityAuth) != c.Env.CommunityAuthHash) {
		return nil, db.ObjectTransactionItems{}, api.Err("forbidden", 401)
	}
	if p.AuthType != "sign_up" && p.AuthType != "sign_in" {
		return nil, db.ObjectTransactionItems{}, api.Err("unsupported authType", 400)
	}

	email := normalize(p.Email)
	userID, wrongProvider, err := signInUser(c, email, p.AuthType, p.ConfirmEmailProvider)
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	if wrongProvider != nil {
		return wrongProvider, db.ObjectTransactionItems{}, nil
	}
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

	if userID != "" {
		put.Body["userId"] = userID
	}
	// The token goes out by SMTP when configured (Send on a nil sender is a
	// no-op); without a relay the documented bootstrap reads the row instead.
	// Round up: a 15-minute config must not integer-divide down to "0 hours"
	// (templates clamp 0 to the 24 h default and lie).
	expirationHours := (expiration + 3599999) / 3600000
	subject, body := srvmail.VerificationEmail(p.AuthType, email, token, expirationHours)
	mailer := c.Env.Email
	c.PostCommit = append(c.PostCommit, func() {
		if err := mailer.Send(email, subject, body); err != nil {
			log.Printf("verification email to %s failed: %v", email, err)
		}
	})
	return map[string]any{"type": "success"},
		db.ObjectTransactionItems{Puts: []db.Put{put}, SoftDeleteKeys: revoked}, nil
}

// Check handles CHECK_EMAIL_TOKEN_VALID: TS email_verifications.ts validates an
// active verification token without consuming it.
func Check(c *api.Context) (any, db.ObjectTransactionItems, error) {
	var p struct {
		Email string `json:"email"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(c.Action.Payload, &p); err != nil {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid payload", 400)
	}
	ev, err := getActiveEmailVerification(c.Ctx, c.Tx, p.Email, p.Token)
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	if ev == nil {
		return nil, db.ObjectTransactionItems{}, api.Err("email token invalid", 401)
	}
	return map[string]any{"type": "success"}, db.ObjectTransactionItems{}, nil
}

// activeEmailVerification mirrors getActiveEmailVerification's checks.
func activeEmailVerification(ev *db.Object, token string) bool {
	if ev == nil || isDeleted(ev) {
		return false
	}
	return crypto.Sha256(token) == crypto.Sha256(bodyStr(ev, "token"))
}

func getActiveEmailVerification(ctx context.Context, tx *sql.Tx, email, token string) (*db.Object, error) {
	ev, err := db.GetDB(ctx, tx, db.DbKey{Pkey: Pkey(email), Skey: token}, nil, "")
	if err != nil || !activeEmailVerification(ev, token) {
		return nil, err
	}
	return ev, nil
}

// VerifyToken mirrors auth.verifyEmailToken: it returns the items that consume the
// verification, or nil when the token is missing, revoked, already used, the wrong
// type, or expired.
func VerifyToken(ctx context.Context, tx *sql.Tx, email, token, authType string, now int64) (*db.ObjectTransactionItems, error) {
	ev, err := getActiveEmailVerification(ctx, tx, email, token)
	if err != nil || ev == nil {
		return nil, err
	}
	if has(ev, "verifiedAt") {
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

// signInUser resolves an existing email-provider user for a sign_in
// verification; non-email-provider accounts yield the signInWrongProviderError
// response unless the client passed confirmEmailProvider.
func signInUser(c *api.Context, email, authType string, confirmEmailProvider bool) (string, any, error) {
	if authType != "sign_in" {
		return "", nil, nil
	}
	rows, err := db.Query(c.Ctx, c.Tx, db.QueryParams{Pkey: []string{"email|" + email}})
	if err != nil {
		return "", nil, err
	}
	var emailUsers []*db.Object
	var otherProviders []map[string]any
	for i := range rows {
		row := &rows[i]
		orgID, _ := row.Body["orgId"].(string)
		userID, _ := row.Body["userId"].(string)
		key := graphkey.OrgUser(orgID, userID)
		user, err := db.GetDB(c.Ctx, c.Tx, key, nil, "")
		if err != nil || user == nil || isDeleted(user) || has(user, "deactivatedAt") {
			continue
		}
		if bodyStr(user, "provider") == "email" {
			emailUsers = append(emailUsers, user)
		} else {
			otherProviders = append(otherProviders, map[string]any{
				"provider":               bodyStr(user, "provider"),
				"externalAuthProviderId": user.Body["externalAuthProviderId"],
			})
		}
	}
	if len(otherProviders) > 0 && !confirmEmailProvider {
		return "", map[string]any{
			"type": "signInWrongProviderError", "error": true,
			"errorReason": "Sign-in with email is not supported. Please choose another provider.",
			"providers":   otherProviders,
		}, nil
	}
	if len(emailUsers) == 0 {
		return "", nil, api.Err("not found", 404)
	}
	body := emailUsers[0].Body
	id, _ := body["id"].(string)
	return id, nil, nil
}
