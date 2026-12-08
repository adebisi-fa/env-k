package graph

import (
	"testing"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

// The same three cases as public/app/tests/__tests__/unit/authz_device_grants.test.ts:
// a grantor whose org role has org_approve_devices_for_permitted but not
// org_manage_user_devices must be checked against the *grantee's* app roles.
func deviceGrantGraph(granteeAppRole string, grantorHasGrant bool) map[string]*db.Object {
	obj := func(id string, body map[string]any) *db.Object {
		body["id"] = id
		return &db.Object{Pkey: "org-1", Skey: "g|" + id, Body: body}
	}
	g := map[string]*db.Object{
		"org-1": obj("org-1", map[string]any{"type": "org", "name": "Org"}),
		"orgrole-approver": obj("orgrole-approver", map[string]any{
			"type": "orgRole", "isDefault": false,
			"permissions":         []any{"org_approve_devices_for_permitted"},
			"canInviteOrgRoleIds": []any{"orgrole-approver"},
		}),
		"user-grantor": obj("user-grantor", map[string]any{
			"type": "orgUser", "orgRoleId": "orgrole-approver", "isCreator": true,
		}),
		"user-grantee": obj("user-grantee", map[string]any{
			"type": "orgUser", "orgRoleId": "orgrole-approver", "isCreator": true,
		}),
		"app-1": obj("app-1", map[string]any{"type": "app", "name": "App"}),
		"approle-approver": obj("approle-approver", map[string]any{
			"type": "appRole", "isDefault": false,
			"permissions":         []any{"app_approve_user_devices"},
			"canInviteAppRoleIds": []any{"approle-grantee"},
			"canManageAppRoleIds": []any{},
		}),
		"approle-grantee": obj("approle-grantee", map[string]any{
			"type": "appRole", "isDefault": false, "permissions": []any{},
		}),
		"approle-uninvitable": obj("approle-uninvitable", map[string]any{
			"type": "appRole", "isDefault": false, "permissions": []any{},
		}),
	}
	if grantorHasGrant {
		g["grant-grantor"] = obj("grant-grantor", map[string]any{
			"type": "appUserGrant", "appId": "app-1", "userId": "user-grantor",
			"appRoleId": "approle-approver",
		})
	}
	g["grant-grantee"] = obj("grant-grantee", map[string]any{
		"type": "appUserGrant", "appId": "app-1", "userId": "user-grantee",
		"appRoleId": granteeAppRole,
	})
	return g
}

func TestCanCreateDeviceGrant(t *testing.T) {
	cases := []struct {
		name            string
		granteeAppRole  string
		grantorHasGrant bool
		want            bool
	}{
		{"grantee role is invitable", "approle-grantee", true, true},
		{"grantee role is not invitable", "approle-uninvitable", true, false},
		{"grantor has no role on the grantee's app", "approle-grantee", false, false},
	}
	for _, c := range cases {
		got := NewCtx(deviceGrantGraph(c.granteeAppRole, c.grantorHasGrant)).
			CanCreateDeviceGrant("user-grantor", "user-grantee")
		if got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
