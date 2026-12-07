package graph

import "github.com/envkey/envkey/public/app/server-go/internal/db"

// UserGraphObject applies the per-type field whitelist to an org graph object,
// mirroring orgGraphObjectToUserGraphObject. Keys the object does not have are
// left out (the TS pick sets them to undefined, which JSON.stringify drops).
func UserGraphObject(o *db.Object) map[string]any {
	fields := userGraphFieldsFor(o)
	if fields == nil {
		// TS returns undefined for an unknown type; the fixture test catches a new
		// model type before it can silently drop objects here.
		return nil
	}
	out := make(map[string]any, len(fields))
	for _, f := range fields {
		if v, ok := o.Body[f]; ok {
			out[f] = v
		}
	}
	return out
}

// userGraphFieldsFor resolves the whitelist, including the four types whose field
// list depends on a field value.
func userGraphFieldsFor(o *db.Object) []string {
	switch bodyStr(o, "type") {
	case "orgUserDevice":
		extra := map[string]string{
			"invite": "inviteId", "deviceGrant": "deviceGrantId", "recoveryKey": "recoveryKeyId",
		}[bodyStr(o, "approvedByType")]
		return withExtra(orgUserDeviceFields, extra)
	case "environment":
		if bodyBool(o, "isSub") {
			return withExtra(environmentFields, "subName", "parentEnvironmentId")
		}
		return withExtra(environmentFields, "settings")
	case "environmentRole":
		if bodyBool(o, "isDefault") {
			return withExtra(environmentRoleFields, "defaultName", "defaultDescription")
		}
		return environmentRoleFields
	case "externalAuthProvider":
		if bodyStr(o, "provider") == "saml" {
			return withExtra(externalAuthProviderFields, "samlSettingsId")
		}
		return externalAuthProviderFields
	}
	return userGraphFields[bodyStr(o, "type")]
}

func withExtra(base []string, extra ...string) []string {
	out := make([]string, 0, len(base)+len(extra))
	out = append(out, base...)
	for _, e := range extra {
		if e != "" {
			out = append(out, e)
		}
	}
	return out
}

// GetUserGraph is the view a client receives: the permitted objects, field
// whitelisted, indexed by id (mirrors getUserGraph).
func GetUserGraph(g map[string]*db.Object, userID, deviceID string) map[string]map[string]any {
	c := NewCtx(g)
	out := map[string]map[string]any{}
	for _, o := range c.PermittedObjects(userID, deviceID) {
		if body := UserGraphObject(o); body != nil {
			out[bodyStr(o, "id")] = body
		}
	}
	return out
}
