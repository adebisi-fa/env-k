package graph

// CanGenerateKey mirrors canGenerateOrRevokeKey: the keyable parent is a server
// or localKey under an app + environment the caller can read, and the caller can
// manage the app's servers (server) or local keys (localKey).
func (c *Ctx) CanGenerateKey(userID, keyableParentID string) bool {
	kp := c.G[keyableParentID]
	if kp == nil {
		return false
	}
	kpType := bodyStr(kp, "type")
	if kpType != "server" && kpType != "localKey" {
		return false
	}
	app := c.G[bodyStr(kp, "appId")]
	if app == nil || bodyStr(app, "type") != "app" {
		return false
	}
	env := c.G[bodyStr(kp, "environmentId")]
	if env == nil || bodyStr(env, "type") != "environment" {
		return false
	}
	if !c.EnvironmentPermissions(bodyStr(env, "id"), userID)["read"] {
		return false
	}
	if kpType == "server" {
		return c.EnvParentPermissions(bodyStr(app, "id"), userID)["app_manage_servers"]
	}
	return c.EnvParentPermissions(bodyStr(app, "id"), userID)["app_manage_local_keys"]
}
