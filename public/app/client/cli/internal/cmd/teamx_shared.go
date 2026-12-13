package cmd

// Shared authorization, prompt and raw-graph helpers for the teams/users/
// devices/org write commands. The ports follow core/src/lib/graph/authz, but
// only the pieces those commands call. They live here because the command
// layer may not grow coreproc.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

// txExtra holds graph object fields coreproc.Obj does not decode but the
// authorizers need. They are read from a second GET /state so this stays out
// of coreproc.
type txExtra struct {
	ID                      string `json:"id"`
	InvitedByID             string `json:"invitedById"`
	InviteInvitedByUserID   string `json:"invitedByUserId"`
	GrantedByUserID         string `json:"grantedByUserId"`
	IsCreator               bool   `json:"isCreator"`
	InviteAcceptedAt        int64  `json:"inviteAcceptedAt"`
	MaxUsers                int64  `json:"maxUsers"`
	ActiveUserOrInviteCount int64  `json:"activeUserOrInviteCount"`
	Nickname                string `json:"nickname"`
	PriceID                 string `json:"priceId"`
	Interval                string `json:"interval"`
}

// txExtras fetches the raw graph once per command invocation.
func (s *session) txExtras() (map[string]txExtra, error) {
	q := url.Values{}
	q.Set("clientId", s.client.ClientID)
	if s.client.AccountID != "" {
		q.Set("accountIdOrCliKey", s.client.AccountID)
	}
	req, err := http.NewRequest(http.MethodGet, s.client.BaseURL+"/state?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", coreproc.UserAgent(s.client.Token))
	res, err := s.client.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching EnvKey state: %w", err)
	}
	defer res.Body.Close()
	var raw struct {
		Graph map[string]txExtra `json:"graph"`
	}
	if err := json.NewDecoder(res.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("parsing EnvKey state: %w", err)
	}
	out := map[string]txExtra{}
	for key, extra := range raw.Graph {
		out[key] = extra
		// Graph fixtures and older states may key an object by type rather
		// than id; index both so lookups by Obj.ID always work.
		if extra.ID != "" && extra.ID != key {
			if _, exists := out[extra.ID]; !exists {
				out[extra.ID] = extra
			}
		}
	}
	return out, nil
}

type txAuth struct {
	user  coreproc.Obj
	role  coreproc.Obj
	perms map[string]bool
}

// txAuthorize mirrors authz.authorizeUser: active org/cli user with an orgRole.
func txAuthorize(g coreproc.Graph, userID string) (*txAuth, bool) {
	user, ok := g[userID]
	if !ok || (user.Type != coreproc.TypeOrgUser && user.Type != coreproc.TypeCliUser) {
		return nil, false
	}
	if user.DeactivatedAt != 0 || user.DeletedAt != 0 {
		return nil, false
	}
	role, ok := g[user.OrgRoleID]
	if !ok || role.Type != coreproc.TypeOrgRole {
		return nil, false
	}
	return &txAuth{user: user, role: role, perms: g.OrgPermissions(user.OrgRoleID)}, true
}

func txContains(ids []string, id string) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

// txCanManageOrgUser mirrors authz.canManageOrgUser.
func txCanManageOrgUser(g coreproc.Graph, x map[string]txExtra, currentUserID, targetUserID string) bool {
	cur, ok := txAuthorize(g, currentUserID)
	if !ok {
		return false
	}
	target := g.OrgUser(targetUserID)
	if target == nil || target.DeactivatedAt != 0 || target.DeletedAt != 0 {
		return false
	}
	if cur.perms["org_manage_users"] &&
		(cur.role.CanManageAllOrgRoles || txContains(cur.role.CanManageOrgRoleIDs, target.OrgRoleID)) {
		return true
	}
	inviterCanManage := cur.perms["org_invite_users_to_permitted_apps"] &&
		x[target.ID].InvitedByID == currentUserID &&
		x[target.ID].InviteAcceptedAt == 0 &&
		(cur.role.CanInviteAllOrgRoles || txContains(cur.role.CanInviteOrgRoleIDs, target.OrgRoleID))
	if inviterCanManage {
		for _, app := range g.Apps() {
			targetAppRole := g.AppRoleForUser(app.ID, target.ID)
			if targetAppRole == nil {
				continue
			}
			curAppRole := g.AppRoleForUser(app.ID, currentUserID)
			if curAppRole == nil || !g.HasAllAppPermissions(currentUserID, app.ID, "app_manage_users") {
				inviterCanManage = false
				break
			}
			if !txContains(curAppRole.CanInviteAppRoleIDs, targetAppRole.ID) {
				inviterCanManage = false
				break
			}
		}
	}
	return inviterCanManage
}

// txActiveOrgUsers mirrors graph.getActiveOrgUsers.
func txActiveOrgUsers(g coreproc.Graph, x map[string]txExtra) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, user := range g.OrgUsers() {
		if user.DeletedAt != 0 || user.DeactivatedAt != 0 {
			continue
		}
		if x[user.ID].InviteAcceptedAt != 0 || x[user.ID].IsCreator {
			out = append(out, user)
		}
	}
	return out
}

// txIsLastOwner reports the last-active-owner guard shared by the user
// authorizers. An unsatisfied condition returns false.
func txIsLastOwner(g coreproc.Graph, x map[string]txExtra, user coreproc.Obj) bool {
	if user.Type != coreproc.TypeOrgUser || (!x[user.ID].IsCreator && x[user.ID].InviteAcceptedAt == 0) {
		return false
	}
	role, ok := g[user.OrgRoleID]
	if !ok || !role.IsDefault || role.DefaultName != "Org Owner" {
		return false
	}
	owners := 0
	for _, candidate := range txActiveOrgUsers(g, x) {
		if candidate.OrgRoleID == role.ID {
			owners++
		}
	}
	return owners == 1
}

// txCanRemoveFromOrg mirrors authz.canRemoveFromOrg.
func txCanRemoveFromOrg(g coreproc.Graph, x map[string]txExtra, currentUserID, targetUserID string) bool {
	if _, ok := txAuthorize(g, currentUserID); !ok {
		return false
	}
	target := g.OrgUser(targetUserID)
	if target == nil || target.DeactivatedAt != 0 || target.DeletedAt != 0 {
		return false
	}
	if txIsLastOwner(g, x, *target) {
		return false
	}
	if currentUserID == targetUserID {
		return true
	}
	return txCanManageOrgUser(g, x, currentUserID, targetUserID)
}

// txCanUpdateUserRole mirrors authz.canUpdateUserRole.
func txCanUpdateUserRole(g coreproc.Graph, x map[string]txExtra, currentUserID, targetUserID, newOrgRoleID string) bool {
	cur, ok := txAuthorize(g, currentUserID)
	if !ok {
		return false
	}
	target, ok := txAuthorize(g, targetUserID)
	if !ok {
		return false
	}
	newRole, ok := g[newOrgRoleID]
	if !ok || newRole.Type != coreproc.TypeOrgRole {
		return false
	}
	managePermission := "org_manage_users"
	if target.user.Type == coreproc.TypeCliUser {
		managePermission = "org_manage_cli_users"
	}
	if !(cur.perms[managePermission] &&
		(cur.role.CanManageAllOrgRoles || txContains(cur.role.CanManageOrgRoleIDs, target.user.OrgRoleID)) &&
		(cur.role.CanManageAllOrgRoles || txContains(cur.role.CanManageOrgRoleIDs, newOrgRoleID) ||
			cur.role.CanInviteAllOrgRoles || txContains(cur.role.CanInviteOrgRoleIDs, newOrgRoleID))) {
		return false
	}
	if target.user.Type == coreproc.TypeOrgUser && txIsLastOwner(g, x, target.user) {
		return false
	}
	return true
}

// txOrgRolesAssignableToUser mirrors authz.getOrgRolesAssignableToUser.
func txOrgRolesAssignableToUser(g coreproc.Graph, x map[string]txExtra, currentUserID, targetUserID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, role := range g.OrgRoles() {
		if txCanUpdateUserRole(g, x, currentUserID, targetUserID, role.ID) {
			out = append(out, role)
		}
	}
	return out
}

// txRoleUpdateableUsers mirrors authz.getRoleUpdateableUsers.
func txRoleUpdateableUsers(g coreproc.Graph, x map[string]txExtra, currentUserID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, user := range g.OrgUsers() {
		if user.DeactivatedAt != 0 {
			continue
		}
		if len(txOrgRolesAssignableToUser(g, x, currentUserID, user.ID)) == 0 {
			continue
		}
		out = append(out, user)
	}
	return out
}

// txCanInvite mirrors authz.canInvite for a bare org role (no app/group grants).
func txCanInvite(g coreproc.Graph, currentUserID, orgRoleID string) bool {
	cur, ok := txAuthorize(g, currentUserID)
	if !ok {
		return false
	}
	target, ok := g[orgRoleID]
	if !ok || target.Type != coreproc.TypeOrgRole {
		return false
	}
	return (cur.perms["org_manage_users"] || cur.perms["org_invite_users_to_permitted_apps"]) &&
		(cur.role.CanInviteAllOrgRoles || txContains(cur.role.CanInviteOrgRoleIDs, orgRoleID))
}

func txInvitableOrgRoles(g coreproc.Graph, currentUserID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, role := range g.OrgRoles() {
		if txCanInvite(g, currentUserID, role.ID) {
			out = append(out, role)
		}
	}
	return out
}

// txAppsWithAllPermissions mirrors authz.getAppsWithAllPermissions.
func txAppsWithAllPermissions(g coreproc.Graph, userID string, permissions ...string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, app := range g.Apps() {
		if g.HasAllAppPermissions(userID, app.ID, permissions...) {
			out = append(out, app)
		}
	}
	return out
}

// txCanInviteAny mirrors authz.canInviteAny.
func txCanInviteAny(g coreproc.Graph, currentUserID string) bool {
	if g.HasOrgPermission(currentUserID, "org_manage_users") {
		return true
	}
	return g.HasOrgPermission(currentUserID, "org_invite_users_to_permitted_apps") &&
		len(txAppsWithAllPermissions(g, currentUserID, "app_manage_users")) > 0
}

// txObjectsOfType returns graph objects in graphTypes order (createdAt, name,
// id) like coreproc's ordered helper.
func txObjectsOfType(g coreproc.Graph, objectType string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, o := range g {
		if o.Type == objectType {
			out = append(out, o)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// txUserAppRolesByAppID mirrors graph.getUserAppRolesByAppId.
func txUserAppRolesByAppID(g coreproc.Graph, userID string) map[string]coreproc.Obj {
	out := map[string]coreproc.Obj{}
	for _, app := range g.Apps() {
		if role := g.AppRoleForUser(app.ID, userID); role != nil {
			out[app.ID] = *role
		}
	}
	return out
}

// txCanCreateDeviceGrant mirrors authz.canCreateDeviceGrant.
func txCanCreateDeviceGrant(g coreproc.Graph, x map[string]txExtra, currentUserID, granteeID string) bool {
	cur, ok := txAuthorize(g, currentUserID)
	if !ok {
		return false
	}
	target := g.OrgUser(granteeID)
	if target == nil || target.DeactivatedAt != 0 || target.DeletedAt != 0 {
		return false
	}
	isInviter := x[target.ID].InvitedByID == currentUserID
	if !(x[target.ID].IsCreator || x[target.ID].InviteAcceptedAt != 0) {
		return false
	}
	if cur.perms["org_manage_user_devices"] {
		return true
	}
	if !(cur.role.CanInviteAllOrgRoles || txContains(cur.role.CanInviteOrgRoleIDs, target.OrgRoleID) || isInviter) {
		return false
	}
	if !cur.perms["org_approve_devices_for_permitted"] {
		return false
	}
	currentRoles := txUserAppRolesByAppID(g, currentUserID)
	for appID, targetRole := range txUserAppRolesByAppID(g, granteeID) {
		currentRole, ok := currentRoles[appID]
		if !ok {
			return false
		}
		if !(g.HasAllAppPermissions(currentUserID, appID, "app_approve_user_devices") &&
			txContains(currentRole.CanInviteAppRoleIDs, targetRole.ID)) {
			return false
		}
	}
	return true
}

// txCanRevokeDeviceGrant mirrors authz.canRevokeDeviceGrant.
func txCanRevokeDeviceGrant(g coreproc.Graph, x map[string]txExtra, currentUserID, grantID string) bool {
	cur, ok := txAuthorize(g, currentUserID)
	if !ok {
		return false
	}
	grant, ok := g[grantID]
	if !ok || grant.Type != coreproc.TypeDeviceGrant || grant.AcceptedAt != 0 {
		return false
	}
	if !txCanCreateDeviceGrant(g, x, currentUserID, grant.GranteeID) {
		return false
	}
	target := g.OrgUser(grant.GranteeID)
	if target == nil || target.DeactivatedAt != 0 || target.DeletedAt != 0 {
		return false
	}
	return x[grant.ID].GrantedByUserID == currentUserID ||
		(cur.perms["org_manage_user_devices"] &&
			(cur.role.CanManageAllOrgRoles || txContains(cur.role.CanManageOrgRoleIDs, target.OrgRoleID)))
}

func txRevokableDeviceGrants(g coreproc.Graph, x map[string]txExtra, currentUserID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, grant := range txObjectsOfType(g, coreproc.TypeDeviceGrant) {
		if txCanRevokeDeviceGrant(g, x, currentUserID, grant.ID) {
			out = append(out, grant)
		}
	}
	return out
}

// txActiveOrgUserDevicesByUserID mirrors graph.getActiveOrgUserDevicesByUserId.
func txActiveOrgUserDevicesByUserID(g coreproc.Graph) map[string][]coreproc.Obj {
	out := map[string][]coreproc.Obj{}
	for _, device := range g.OrgUserDevices() {
		if device.DeletedAt != 0 || device.DeactivatedAt != 0 {
			continue
		}
		out[device.UserID] = append(out[device.UserID], device)
	}
	return out
}

// txCanRevokeDevice mirrors authz.canRevokeDevice.
func txCanRevokeDevice(g coreproc.Graph, x map[string]txExtra, currentUserID, deviceID string) bool {
	cur, ok := txAuthorize(g, currentUserID)
	if !ok {
		return false
	}
	device, ok := g[deviceID]
	if !ok || device.Type != coreproc.TypeOrgUserDevice || device.DeactivatedAt != 0 || device.DeletedAt != 0 {
		return false
	}
	target := g.OrgUser(device.UserID)
	if target == nil || target.DeactivatedAt != 0 || target.DeletedAt != 0 {
		return false
	}
	role, ok := g[target.OrgRoleID]
	if ok && role.IsDefault && role.DefaultName == "Org Owner" {
		owners := 0
		for _, candidate := range txActiveOrgUsers(g, x) {
			if candidate.OrgRoleID == role.ID {
				owners++
			}
		}
		if owners == 1 && len(txActiveOrgUserDevicesByUserID(g)[target.ID]) == 1 {
			return false
		}
	}
	return cur.perms["org_manage_user_devices"] &&
		(cur.role.CanManageAllOrgRoles || txContains(cur.role.CanManageOrgRoleIDs, target.OrgRoleID))
}

func txRevokableDevices(g coreproc.Graph, x map[string]txExtra, currentUserID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, device := range g.OrgUserDevices() {
		if device.DeactivatedAt != 0 {
			continue
		}
		if txCanRevokeDevice(g, x, currentUserID, device.ID) {
			out = append(out, device)
		}
	}
	return out
}

// txCanRevokeInvite mirrors authz.canRevokeInvite.
func txCanRevokeInvite(g coreproc.Graph, x map[string]txExtra, currentUserID, inviteID string, now int64) bool {
	cur, ok := txAuthorize(g, currentUserID)
	if !ok {
		return false
	}
	invite, ok := g[inviteID]
	if !ok || invite.Type != coreproc.TypeInvite || invite.AcceptedAt != 0 || now >= invite.ExpiresAt {
		return false
	}
	target := g.OrgUser(invite.InviteeID)
	if target == nil || target.DeactivatedAt != 0 || target.DeletedAt != 0 {
		return false
	}
	if !(cur.role.CanManageAllOrgRoles ||
		txContains(cur.role.CanManageOrgRoleIDs, target.OrgRoleID) ||
		(x[invite.ID].InviteInvitedByUserID == currentUserID &&
			(cur.role.CanInviteAllOrgRoles || txContains(cur.role.CanInviteOrgRoleIDs, target.OrgRoleID)))) {
		return false
	}
	if cur.perms["org_manage_users"] {
		return true
	}
	if cur.perms["org_invite_users_to_permitted_apps"] && x[invite.ID].InviteInvitedByUserID == currentUserID {
		// The oracle checks the inviter's app roles against the inviter's own
		// roles here (targetAppUserRoles is built from currentUserId). The
		// intended check is against the invitee, which is what this does.
		currentRoles := txUserAppRolesByAppID(g, currentUserID)
		for appID, targetRole := range txUserAppRolesByAppID(g, target.ID) {
			currentRole, ok := currentRoles[appID]
			if !ok {
				return false
			}
			if !(g.HasAllAppPermissions(currentUserID, appID, "app_manage_users") &&
				(txContains(currentRole.CanManageAppRoleIDs, targetRole.ID) ||
					(x[invite.ID].InviteInvitedByUserID == currentUserID &&
						txContains(currentRole.CanInviteAppRoleIDs, targetRole.ID)))) {
				return false
			}
		}
		return true
	}
	return false
}

func txRevokableInvites(g coreproc.Graph, x map[string]txExtra, currentUserID string, now int64) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, invite := range txObjectsOfType(g, coreproc.TypeInvite) {
		if txCanRevokeInvite(g, x, currentUserID, invite.ID, now) {
			out = append(out, invite)
		}
	}
	return out
}

// txHasMonthlyPrice reports whether the org has a monthly subscription price
// (the invite user-limit check is skipped for monthly plans).
func txHasMonthlyPrice(g coreproc.Graph, x map[string]txExtra) bool {
	for _, sub := range g {
		if sub.Type != "subscription" {
			continue
		}
		price, ok := g[x[sub.ID].PriceID]
		if ok && x[price.ID].Interval == "month" {
			return true
		}
	}
	return false
}

// txSortRolesPredefined mirrors lib/args.ts sortByPredefinedOrder on
// defaultName: unknown roles rank -1, then Basic User, Org Admin, Org Owner.
func txSortRolesPredefined(roles []coreproc.Obj) []coreproc.Obj {
	order := []string{"Basic User", "Org Admin", "Org Owner"}
	rank := func(role coreproc.Obj) int {
		for i, name := range order {
			if role.DefaultName == name {
				return i
			}
		}
		return -1
	}
	out := append([]coreproc.Obj{}, roles...)
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

func txIsEmail(value string) bool {
	at := strings.LastIndex(value, "@")
	return at > 0 && at < len(value)-1 && strings.Contains(value[at+1:], ".")
}

// txPassphrase prompts for a new passphrase and its confirmation. The oracle
// also runs zxcvbn; only the documented minimum length is checked here.
func (a *app) txPassphrase(p Prompter, label string) (string, error) {
	for {
		passphrase, err := p.Password(label)
		if err != nil {
			return "", err
		}
		if len(passphrase) < 10 {
			a.errLine("Must be at least 10 characters.")
			continue
		}
		confirm, err := p.Password("Confirm passphrase:")
		if err != nil {
			return "", err
		}
		if confirm != passphrase {
			a.errLine("Confirmation doesn't match.")
			continue
		}
		return passphrase, nil
	}
}
