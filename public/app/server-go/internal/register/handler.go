package register

import (
	"encoding/json"
	"strings"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/emailverify"
)

// Register handles REGISTER: the community guards, the email-verification token,
// then the default org graph.
func Register(c *api.Context) (any, db.ObjectTransactionItems, error) {
	var p Payload
	if err := json.Unmarshal(c.Action.Payload, &p); err != nil {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid payload", 400)
	}

	// community edition gate: registration is closed unless the shared secret matches
	if c.Env.CommunityAuthHash == "" || p.HostType != "community" || p.CommunityAuth == "" ||
		crypto.Sha256(p.CommunityAuth) != c.Env.CommunityAuthHash {
		return nil, db.ObjectTransactionItems{}, api.Err("forbidden", 401)
	}
	if p.HostType == "cloud" {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid host", 400)
	}
	if c.Action.Meta.Client.ClientVersion == "" {
		return nil, db.ObjectTransactionItems{}, api.Err("client version required", 400)
	}

	items := db.ObjectTransactionItems{}
	if p.Provider == "email" {
		if p.EmailVerificationToken == "" {
			return nil, items, api.Err("email verification code required", 400)
		}
		used, err := emailverify.VerifyToken(c.Ctx, c.Tx,
			strings.ToLower(strings.TrimSpace(p.User.Email)),
			p.EmailVerificationToken, "sign_up", c.Now)
		if err != nil {
			return nil, items, err
		}
		if used == nil {
			return nil, items, api.Err("email verification code invalid", 401)
		}
		items = db.Merge(items, *used)
	}

	session, err := Seed(&p, c.Now)
	if err != nil {
		return nil, items, err
	}
	items = db.Merge(items, session.Items)

	resp, err := session.Response(c.Now, c.Env.DeploymentTag, c.Env.NodeEnv)
	if err != nil {
		return nil, items, err
	}
	return resp, items, nil
}
