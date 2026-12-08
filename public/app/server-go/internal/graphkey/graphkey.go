// Package graphkey builds the EAV (pkey,skey) keys for graph objects, mirroring
// api/shared/src/graph_key.ts verbatim. Every graph object is stored under
// pkey = orgId and skey = "g|<type>|<id>|..."; the last id is the secondaryIndex
// (used by secondaryIndex-scoped queries in later clusters, not by getDb).
package graphkey

import "github.com/envkey/envkey/public/app/server-go/internal/db"

func graphKey(orgID, typ string, ids ...string) db.DbKey {
	skey := "g|" + typ
	for _, id := range ids {
		skey += "|" + id
	}
	key := db.DbKey{Pkey: orgID, Skey: skey}
	if len(ids) > 0 {
		key.SecondaryIndex = ids[len(ids)-1]
	}
	return key
}

func Org(orgID string) db.DbKey { return graphKey(orgID, "org") }
func OrgUserDevice(orgID, userID, id string) db.DbKey {
	return graphKey(orgID, "orgUserDevice", userID, id)
}
func App(orgID, id string) db.DbKey             { return graphKey(orgID, "app", id) }
func Block(orgID, id string) db.DbKey           { return graphKey(orgID, "block", id) }
func Server(orgID, appID, id string) db.DbKey   { return graphKey(orgID, "server", appID, id) }
func LocalKey(orgID, appID, id string) db.DbKey { return graphKey(orgID, "localKey", appID, id) }
func OrgRole(orgID, id string) db.DbKey         { return graphKey(orgID, "orgRole", id) }
func AppRole(orgID, id string) db.DbKey         { return graphKey(orgID, "appRole", id) }
func EnvironmentRole(orgID, id string) db.DbKey {
	return graphKey(orgID, "environmentRole", id)
}
func VariableGroup(orgID, envParentID, id string) db.DbKey {
	return graphKey(orgID, "variableGroup", envParentID, id)
}
func Group(orgID, id string) db.DbKey   { return graphKey(orgID, "group", id) }
func OrgUser(orgID, id string) db.DbKey { return graphKey(orgID, "orgUser", id) }
func CliUser(orgID, id string) db.DbKey { return graphKey(orgID, "cliUser", id) }
func RecoveryKey(orgID, userID, id string) db.DbKey {
	return graphKey(orgID, "recoveryKey", userID, id)
}
func Environment(orgID, envParentID, id string) db.DbKey {
	return graphKey(orgID, "environment", envParentID, id)
}
func GeneratedEnvkey(orgID, envParentID, envkeyIDPart string) db.DbKey {
	return graphKey(orgID, "generatedEnvkey", envParentID, envkeyIDPart)
}
func ExternalAuthProvider(orgID, id string) db.DbKey {
	return graphKey(orgID, "externalAuthProvider", id)
}
func ScimProvisioningProvider(orgID, id string) db.DbKey {
	return graphKey(orgID, "scimProvisioningProvider", id)
}
func DeviceGrant(orgID, userID, id string) db.DbKey {
	return graphKey(orgID, "deviceGrant", userID, id)
}
func Invite(orgID, userID, id string) db.DbKey { return graphKey(orgID, "invite", userID, id) }
func AppUserGrant(orgID, appID, userID, id string) db.DbKey {
	return graphKey(orgID, "appUserGrant", appID, userID, id)
}
func AppBlock(orgID, appID, blockID, id string) db.DbKey {
	return graphKey(orgID, "appBlock", appID, blockID, id)
}
func GroupMembership(orgID, objectID, id string) db.DbKey {
	return graphKey(orgID, "groupMembership", objectID, id)
}
func AppUserGroup(orgID, appID, id string) db.DbKey {
	return graphKey(orgID, "appUserGroup", appID, id)
}
func AppGroupUserGroup(orgID, appGroupID, id string) db.DbKey {
	return graphKey(orgID, "appGroupUserGroup", appGroupID, id)
}
func AppGroupUser(orgID, appGroupID, id string) db.DbKey {
	return graphKey(orgID, "appGroupUser", appGroupID, id)
}
func AppGroupBlock(orgID, appGroupID, id string) db.DbKey {
	return graphKey(orgID, "appGroupBlock", appGroupID, id)
}
func AppBlockGroup(orgID, appID, id string) db.DbKey {
	return graphKey(orgID, "appBlockGroup", appID, id)
}
func AppGroupBlockGroup(orgID, appGroupID, id string) db.DbKey {
	return graphKey(orgID, "appGroupBlockGroup", appGroupID, id)
}
func IncludedAppRole(orgID, appID, id string) db.DbKey {
	return graphKey(orgID, "includedAppRole", appID, id)
}
func AppRoleEnvironmentRole(orgID, id string) db.DbKey {
	return graphKey(orgID, "appRoleEnvironmentRole", id)
}
func PubkeyRevocationRequest(orgID, id string) db.DbKey {
	return graphKey(orgID, "pubkeyRevocationRequest", id)
}
func RootPubkeyReplacement(orgID, id string) db.DbKey {
	return graphKey(orgID, "rootPubkeyReplacement", id)
}
func Customer(orgID string) db.DbKey          { return graphKey(orgID, "customer") }
func Subscription(orgID, id string) db.DbKey  { return graphKey(orgID, "subscription", id) }
func PaymentSource(orgID, id string) db.DbKey { return graphKey(orgID, "paymentSource", id) }
func VantaConnectedAccount(orgID, id string) db.DbKey {
	return graphKey(orgID, "vantaConnectedAccount", id)
}
