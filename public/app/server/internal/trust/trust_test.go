package trust

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/auth"
	"github.com/envkey/envkey/public/app/server/internal/crypto"
	"github.com/envkey/envkey/public/app/server/internal/db"
)

func trustObj(body map[string]any) *db.Object { return &db.Object{Body: body} }

func TestTrustedRootItems(t *testing.T) {
	target := &db.Object{Pkey: "org", Skey: "g|orgUserDevice|u|dev",
		Body: map[string]any{"type": "orgUserDevice", "id": "dev", "name": "d"}}
	repl := &db.Object{Pkey: "org", Skey: "g|rootPubkeyReplacement|r1",
		Body: map[string]any{"type": "rootPubkeyReplacement", "id": "r1",
			"processedAtById": map[string]any{"dev": false, "other": false}}}
	raw := json.RawMessage(`{"data":"new"}`)
	items, err := trustedRootItems(target, []*db.Object{repl}, raw, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(items.Puts) != 1 || items.Puts[0].Body["trustedRootUpdatedAt"] != int64(200) {
		t.Fatalf("target put = %+v", items.Puts)
	}
	root, _ := json.Marshal(items.Puts[0].Body["signedTrustedRoot"])
	if string(root) != `{"data":"new"}` {
		t.Fatalf("signedTrustedRoot = %s", root)
	}
	if len(items.Updates) != 1 || items.Updates[0].Key.Skey != "g|rootPubkeyReplacement|r1" {
		t.Fatalf("replacement updates = %+v", items.Updates)
	}
	processed, _ := items.Updates[0].Obj.Body["processedAtById"].(map[string]any)
	if processed["dev"] != int64(200) || processed["other"] != false {
		t.Fatalf("processedAtById = %+v", processed)
	}
	if items.Updates[0].Obj.DeletedAt != nil {
		t.Fatal("replacement with pending target deleted early")
	}

	// Last target completes: row gets deletedAt now.
	repl2 := &db.Object{Pkey: "org", Skey: "g|rootPubkeyReplacement|r2",
		Body: map[string]any{"type": "rootPubkeyReplacement", "id": "r2",
			"processedAtById": map[string]any{"dev": false, "other": int64(150)}}}
	items, err = trustedRootItems(target, []*db.Object{repl2}, raw, 200)
	if err != nil {
		t.Fatal(err)
	}
	if items.Updates[0].Obj.DeletedAt == nil || *items.Updates[0].Obj.DeletedAt != 200 {
		t.Fatal("fully processed replacement not soft-deleted")
	}

	// Errors: missing, already processed, deleted.
	if _, err := trustedRootItems(target, nil, raw, 200); !isAPIErr(err, 404, "Root pubkey replacement missing") {
		t.Fatalf("missing replacement err = %v", err)
	}
	already := &db.Object{Pkey: "org", Skey: "g|rootPubkeyReplacement|r3",
		Body: map[string]any{"type": "rootPubkeyReplacement", "id": "r3",
			"processedAtById": map[string]any{"dev": int64(100)}}}
	if _, err := trustedRootItems(target, []*db.Object{already}, raw, 200); !isAPIErr(err, 400, "Root pubkey already processed or not valid for this user / device") {
		t.Fatalf("already processed err = %v", err)
	}
	deletedAt := int64(100)
	deleted := &db.Object{Pkey: "org", Skey: "g|rootPubkeyReplacement|r4", DeletedAt: &deletedAt,
		Body: map[string]any{"type": "rootPubkeyReplacement", "id": "r4",
			"processedAtById": map[string]any{"dev": false}}}
	if _, err := trustedRootItems(target, []*db.Object{deleted}, raw, 200); !isAPIErr(err, 400, "Root pubkey already processed or not valid for this user / device") {
		t.Fatalf("deleted replacement err = %v", err)
	}
}

func isAPIErr(err error, status int, msg string) bool {
	var apiErr *api.Error
	return errors.As(err, &apiErr) && apiErr.Status == status && apiErr.Message == msg
}

func revokeFixture() (map[string]*db.Object, *api.Context) {
	org := trustObj(map[string]any{"type": "org", "id": "org"})
	owner := trustObj(map[string]any{"type": "orgUser", "id": "owner", "orgRoleId": "ownerRole",
		"isCreator": true, "inviteAcceptedAt": 1})
	adminDev := trustObj(map[string]any{"type": "orgUserDevice", "id": "adminDev",
		"userId": "owner", "pubkey": json.RawMessage(`{"keys":{"signingKey":"admin"}}`)})
	targetDev := trustObj(map[string]any{"type": "orgUserDevice", "id": "targetDev",
		"userId": "owner", "pubkey": json.RawMessage(`{"keys":{"signingKey":"target"}}`)})
	keyable := trustObj(map[string]any{"type": "server", "id": "srv", "appId": "app",
		"signedById": "targetDev", "pubkey": json.RawMessage(`{"keys":{"signingKey":"old"}}`)})
	g := map[string]*db.Object{
		"org": org,
		"ownerRole": trustObj(map[string]any{"type": "orgRole", "id": "ownerRole",
			"isDefault": true, "defaultName": "Org Owner"}),
		"basicRole": trustObj(map[string]any{"type": "orgRole", "id": "basicRole",
			"isDefault": true, "defaultName": "Basic User"}),
		"owner": owner,
		"basic": trustObj(map[string]any{"type": "orgUser", "id": "basic", "orgRoleId": "basicRole",
			"inviteAcceptedAt": 1}),
		"adminDev":  adminDev,
		"targetDev": targetDev,
		"srv":       keyable,
		"req1": trustObj(map[string]any{"type": "pubkeyRevocationRequest", "id": "req1",
			"targetId": "targetDev"}),
	}
	c := &api.Context{
		Now: 500,
		Auth: &auth.Context{
			Type: "tokenAuthContext", Org: org, User: owner,
			OrgUserDevice: adminDev,
		},
		Action: &api.Action{Type: "envkey/api/REVOKE_TRUSTED_PUBKEYS"},
	}
	return g, c
}

func TestRevokeTrustedPubkeys(t *testing.T) {
	g, c := revokeFixture()
	payload := json.RawMessage(`{"byRequestId":{"req1":"targetDev"},"signedPubkeys":{"srv":{"keys":{"signingKey":"new"}}}}`)
	if err := RevokeTrustedPubkeys.Authorize(c, payload, g); err != nil {
		t.Fatal(err)
	}
	res, err := RevokeTrustedPubkeys.Update(c, payload, g, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	if g["targetDev"].DeletedAt == nil || *g["targetDev"].DeletedAt != c.Now {
		t.Fatal("target device not soft-deleted")
	}
	if g["req1"].DeletedAt == nil || *g["req1"].DeletedAt != c.Now {
		t.Fatal("revocation request not soft-deleted")
	}
	if g["srv"].Body["signedById"] != "adminDev" ||
		g["srv"].Body["pubkeyId"] != crypto.GetPubkeyHashRaw(json.RawMessage(`{"keys":{"signingKey":"new"}}`)) {
		t.Fatalf("re-signed server = %+v", g["srv"].Body)
	}
	if res.LogTargets == nil || len(res.LogTargets) != 0 {
		t.Fatalf("log targets = %#v, want explicit empty", res.LogTargets)
	}

	// Missing trust chain for a root target must deny.
	gRoot, cRoot := revokeFixture()
	gRoot["targetDev"].Body["isRoot"] = true
	rootPayload := json.RawMessage(`{"byRequestId":{"req1":"targetDev"},"signedPubkeys":{}}`)
	if err := RevokeTrustedPubkeys.Authorize(cRoot, rootPayload, gRoot); err == nil {
		t.Fatal("root revocation without trust chain authorized")
	} else {
		var apiErr *api.Error
		if !errors.As(err, &apiErr) || apiErr.Status != 403 {
			t.Fatalf("root revocation err = %v", err)
		}
	}
	rootWithChain := json.RawMessage(`{"byRequestId":{"req1":"targetDev"},"replacingRootTrustChain":{"data":"c"},"signedTrustedRoot":{"data":"r"}}`)
	// CanRevokeTrustedUserPubkey still requires no signed keyables; adminDev is
	// owner and targetDev has signed srv, so clear that for this check.
	delete(gRoot, "srv")
	if err := RevokeTrustedPubkeys.Authorize(cRoot, rootWithChain, gRoot); err != nil {
		t.Fatalf("root revocation with trust chain: %v", err)
	}

	// Basic role denied.
	gBasic, cBasic := revokeFixture()
	cBasic.Auth.User = gBasic["basic"]
	cBasic.Auth.OrgUserDevice = trustObj(map[string]any{"type": "orgUserDevice", "id": "basicDev", "userId": "basic"})
	if err := RevokeTrustedPubkeys.Authorize(cBasic, payload, gBasic); err == nil {
		t.Fatal("basic role authorized revoked trusted pubkeys")
	} else {
		var apiErr *api.Error
		if !errors.As(err, &apiErr) || apiErr.Status != 403 {
			t.Fatalf("basic revocation err = %v", err)
		}
	}
}
