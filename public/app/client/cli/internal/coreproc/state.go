package coreproc

import (
	"encoding/json"
	"sort"
)

// Auth is the persisted subset of Client.ClientUserAuth the read commands use.
type Auth struct {
	Type                   string          `json:"type"`
	Token                  string          `json:"token"`
	UserID                 string          `json:"userId"`
	OrgID                  string          `json:"orgId"`
	Email                  string          `json:"email"`
	FirstName              string          `json:"firstName"`
	LastName               string          `json:"lastName"`
	Provider               string          `json:"provider"`
	DeviceID               string          `json:"deviceId"`
	Privkey                json.RawMessage `json:"privkey"`
	OrgName                string          `json:"orgName"`
	DeviceName             string          `json:"deviceName"`
	HostURL                string          `json:"hostUrl"`
	HostType               string          `json:"hostType"`
	ExternalAuthProviderID string          `json:"externalAuthProviderId"`
	DeploymentTag          string          `json:"deploymentTag"`
	RequiresPassphrase     bool            `json:"requiresPassphrase"`
	RequiresLockout        bool            `json:"requiresLockout"`
	LockoutMs              int64           `json:"lockoutMs"`
}

// HasPrivkey reports whether the account can decrypt org data.
func (a Auth) HasPrivkey() bool {
	return len(a.Privkey) > 0 && string(a.Privkey) != "null"
}

// Obj is the subset of Client.Graph.UserGraphObject fields the read commands
// need. Unknown fields are ignored.
type Obj struct {
	Type                         string           `json:"type"`
	ID                           string           `json:"id"`
	Name                         string           `json:"name"`
	Email                        string           `json:"email"`
	FirstName                    string           `json:"firstName"`
	LastName                     string           `json:"lastName"`
	Provider                     string           `json:"provider"`
	OrgRoleID                    string           `json:"orgRoleId"`
	AutoAppRoleID                string           `json:"autoAppRoleId"`
	AppRoleID                    string           `json:"appRoleId"`
	AppID                        string           `json:"appId"`
	BlockID                      string           `json:"blockId"`
	EnvkeyShort                  string           `json:"envkeyShort"`
	EnvkeyIDPartHash             string           `json:"envkeyIdPartHash"`
	UserID                       string           `json:"userId"`
	GroupID                      string           `json:"groupId"`
	UserGroupID                  string           `json:"userGroupId"`
	AppGroupID                   string           `json:"appGroupId"`
	AppGroupBlockID              string           `json:"appGroupBlockId"`
	BlockGroupID                 string           `json:"blockGroupId"`
	ObjectID                     string           `json:"objectId"`
	CreatorID                    string           `json:"creatorId"`
	InvitedByID                  string           `json:"invitedById"`
	InviteeID                    string           `json:"inviteeId"`
	GranteeID                    string           `json:"granteeId"`
	KeyableParentID              string           `json:"keyableParentId"`
	ObjectType                   string           `json:"objectType"`
	EnvironmentID                string           `json:"environmentId"`
	EnvironmentRoleID            string           `json:"environmentRoleId"`
	EnvParentID                  string           `json:"envParentId"`
	EnvUpdatedAt                 int64            `json:"envUpdatedAt"`
	ReencryptionRequiredAt       int64            `json:"reencryptionRequiredAt"`
	LocalsUpdatedAtByUser        map[string]int64 `json:"localsUpdatedAtByUserId"`
	LocalsReencryptionRequiredAt map[string]int64 `json:"localsReencryptionRequiredAt"`
	IsSub                        bool             `json:"isSub"`
	SubName                      string           `json:"subName"`
	ParentEnvironmentID          string           `json:"parentEnvironmentId"`
	OrderIndex                   *int64           `json:"orderIndex"`
	IsDefault                    bool             `json:"isDefault"`
	DefaultName                  string           `json:"defaultName"`
	Description                  string           `json:"description"`
	Permissions                  []string         `json:"permissions"`
	ExtendsRoleID                string           `json:"extendsRoleId"`
	AddPermissions               []string         `json:"addPermissions"`
	RemovePermissions            []string         `json:"removePermissions"`
	CanManageAppRoleIDs          []string         `json:"canManageAppRoleIds"`
	CanInviteAppRoleIDs          []string         `json:"canInviteAppRoleIds"`
	CanManageOrgRoleIDs          []string         `json:"canManageOrgRoleIds"`
	CanInviteOrgRoleIDs          []string         `json:"canInviteOrgRoleIds"`
	CanManageAllOrgRoles         bool             `json:"canManageAllOrgRoles"`
	CanInviteAllOrgRoles         bool             `json:"canInviteAllOrgRoles"`
	DefaultAllApps               bool             `json:"defaultAllApps"`
	DefaultAllBlocks             bool             `json:"defaultAllBlocks"`
	HasLocalKeys                 bool             `json:"hasLocalKeys"`
	HasServers                   bool             `json:"hasServers"`
	CanHaveCliUsers              bool             `json:"canHaveCliUsers"`
	HasFullEnvPermissions        bool             `json:"hasFullEnvironmentPermissions"`
	MaxDevices                   int64            `json:"maxDevices"`
	MaxServerEnvkeys             int64            `json:"maxServerEnvkeys"`
	ExpiresAt                    int64            `json:"expiresAt"`
	AcceptedAt                   int64            `json:"acceptedAt"`
	RedeemedAt                   int64            `json:"redeemedAt"`
	AutoGenerated                bool             `json:"autoGenerated"`
	Provisional                  bool             `json:"provisional"`
	DeviceLikeCount              int64            `json:"deviceLikeCount"`
	ServerEnvkeyCount            int64            `json:"serverEnvkeyCount"`
	DeletedAt                    int64            `json:"deletedAt"`
	DeactivatedAt                int64            `json:"deactivatedAt"`
	CreatedAt                    int64            `json:"createdAt"`
	EnvsOrLocalsUpdatedAt        int64            `json:"envsOrLocalsUpdatedAt"`
	Settings                     json.RawMessage  `json:"settings"`
}

// Graph is Client.Graph.UserGraph.
type Graph map[string]Obj

// EnvBlob is one state.envs entry: {key, env}.
type EnvBlob struct {
	Key string          `json:"key"`
	Env json.RawMessage `json:"env"`
}

// GeneratedEnvkey is one state.generatedEnvkeys entry: the plaintext key parts
// returned by key-generating actions until CLEAR_GENERATED_ENVKEY removes it.
type GeneratedEnvkey struct {
	EnvkeyIDPart  string `json:"envkeyIdPart"`
	EncryptionKey string `json:"encryptionKey"`
}

// GeneratedCliUser is one state.generatedCliUsers entry.
type GeneratedCliUser struct {
	CliKey string `json:"cliKey"`
}

// ChangesetAction is one replayable env-update action inside a changeset.
type ChangesetAction struct {
	Type    string `json:"type"`
	Payload struct {
		Diffs   json.RawMessage `json:"diffs"`
		Reverse json.RawMessage `json:"reverse"`
	} `json:"payload"`
	Meta struct {
		EnvParentID   string   `json:"envParentId"`
		EnvironmentID string   `json:"environmentId"`
		EntryKeys     []string `json:"entryKeys"`
	} `json:"meta"`
}

// Changeset is Client.Env.Changeset (the subset versions list consumes).
type Changeset struct {
	Actions       []ChangesetAction `json:"actions"`
	Message       string            `json:"message"`
	CreatedAt     int64             `json:"createdAt"`
	EncryptedByID string            `json:"encryptedById"`
	CreatedByID   string            `json:"createdById"`
	ID            string            `json:"id"`
}

// ChangesetsBlob is state.changesets[environmentId].
type ChangesetsBlob struct {
	Key        string      `json:"key"`
	Changesets []Changeset `json:"changesets"`
}

// State is the subset of Client.State the read commands consume.
type State struct {
	Locked                  bool                       `json:"locked"`
	OrgUserAccounts         map[string]Auth            `json:"orgUserAccounts"`
	CliKeyAccounts          map[string]Auth            `json:"cliKeyAccounts"`
	DefaultAccountID        string                     `json:"defaultAccountId"`
	DefaultDeviceName       string                     `json:"defaultDeviceName"`
	RequiresPassphrase      bool                       `json:"requiresPassphrase"`
	LockoutMs               *int64                     `json:"lockoutMs"`
	Graph                   Graph                      `json:"graph"`
	GraphUpdatedAt          *int64                     `json:"graphUpdatedAt"`
	Envs                    map[string]EnvBlob         `json:"envs"`
	EnvsFetchedAt           map[string]int64           `json:"envsFetchedAt"`
	Changesets              map[string]ChangesetsBlob  `json:"changesets"`
	ChangesetsFetchedAt     map[string]int64           `json:"changesetsFetchedAt"`
	GeneratedEnvkeys        map[string]GeneratedEnvkey `json:"generatedEnvkeys"`
	GeneratedCliUsers       []GeneratedCliUser         `json:"generatedCliUsers"`
	GeneratedRecoveryKey    json.RawMessage            `json:"generatedRecoveryKey"`
	GeneratedInvites        []json.RawMessage          `json:"generatedInvites"`
	GeneratedDeviceGrants   []json.RawMessage          `json:"generatedDeviceGrants"`
	LoadedInvite            json.RawMessage            `json:"loadedInvite"`
	LoadedDeviceGrant       json.RawMessage            `json:"loadedDeviceGrant"`
	CompletedExternalAuth   json.RawMessage            `json:"completedExternalAuth"`
	PendingEnvUpdates       []json.RawMessage          `json:"pendingEnvUpdates"`
	LoggedActionsWithTxnIDs []json.RawMessage          `json:"loggedActionsWithTransactionIds"`
	LogsTotalCount          *int64                     `json:"logsTotalCount"`
	DeletedGraph            Graph                      `json:"deletedGraph"`
	PendingSelfHosted       []json.RawMessage          `json:"pendingSelfHostedDeployments"`
}

// OrgSettings is Model.OrgSettings.
type OrgSettings struct {
	Auth struct {
		InviteExpirationMs      int64 `json:"inviteExpirationMs"`
		DeviceGrantExpirationMs int64 `json:"deviceGrantExpirationMs"`
		TokenExpirationMs       int64 `json:"tokenExpirationMs"`
	} `json:"auth"`
	Crypto struct {
		RequiresPassphrase bool  `json:"requiresPassphrase"`
		RequiresLockout    bool  `json:"requiresLockout"`
		LockoutMs          int64 `json:"lockoutMs"`
	} `json:"crypto"`
	Envs struct {
		AutoCommitLocals bool `json:"autoCommitLocals"`
		AutoCaps         bool `json:"autoCaps"`
	} `json:"envs"`
}

// Org returns the graph's org object.
func (g Graph) Org() *Obj {
	for _, o := range g {
		if o.Type == "org" {
			copy := o
			return &copy
		}
	}
	return nil
}

// Objects returns every graph object.
func (g Graph) Objects() []Obj {
	out := make([]Obj, 0, len(g))
	for _, o := range g {
		out = append(out, o)
	}
	return out
}

// OrgUser returns an org user by id.
func (g Graph) OrgUser(id string) *Obj {
	if o, ok := g[id]; ok && o.Type == "orgUser" {
		copy := o
		return &copy
	}
	return nil
}

// OrgUsers returns org users sorted by lastName (graphTypes order).
func (g Graph) OrgUsers() []Obj {
	out := make([]Obj, 0)
	for _, o := range g {
		if o.Type == "orgUser" {
			out = append(out, o)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastName < out[j].LastName })
	return out
}

// Apps returns apps sorted by name.
func (g Graph) Apps() []Obj {
	out := make([]Obj, 0)
	for _, o := range g {
		if o.Type == "app" {
			out = append(out, o)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// App finds an app by id or case-insensitive name (lib/args.ts findApp).
func (g Graph) App(nameOrID string) *Obj {
	if o, ok := g[nameOrID]; ok && o.Type == "app" {
		copy := o
		return &copy
	}
	for _, o := range g.Apps() {
		if equalFold(o.Name, nameOrID) {
			copy := o
			return &copy
		}
	}
	return nil
}

// Block finds a block by case-insensitive name or id (lib/args.ts findBlock).
func (g Graph) Block(nameOrID string) *Obj {
	for id, o := range g {
		if o.Type == "block" && (equalFold(o.Name, nameOrID) || equalFold(id, nameOrID)) {
			copy := o
			return &copy
		}
	}
	return nil
}

// Environments returns environments in graphTypes order: role orderIndex, then
// the Development/Staging/Production default order, then name (stable).
func (g Graph) Environments() []Obj {
	out := make([]Obj, 0)
	for _, o := range g {
		if o.Type == "environment" {
			out = append(out, o)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return g.envLess(out[i], out[j])
	})
	return out
}

// envLess approximates graphTypes' sortBy key: role.orderIndex when present,
// otherwise the Development/Staging/Production prefix plus the env name.
func (g Graph) envLess(a, b Obj) bool {
	ra, aok := g[a.EnvironmentRoleID]
	rb, bok := g[b.EnvironmentRoleID]
	if aok && bok && ra.OrderIndex != nil && rb.OrderIndex != nil {
		if *ra.OrderIndex != *rb.OrderIndex {
			return *ra.OrderIndex < *rb.OrderIndex
		}
		if a.CreatedAt != b.CreatedAt {
			return a.CreatedAt < b.CreatedAt
		}
		return a.ID < b.ID
	}
	rank := func(e Obj, role Obj) (int, string) {
		if role.DefaultName == "Development" {
			return 0, ""
		}
		if role.DefaultName == "Staging" {
			return 1, ""
		}
		if role.DefaultName == "Production" {
			return 2, ""
		}
		return 3, g.EnvName(e.ID)
	}
	ar, an := rank(a, ra)
	br, bn := rank(b, rb)
	if ar != br {
		return ar < br
	}
	if an != bn {
		return an < bn
	}
	return a.ID < b.ID
}

// EnvironmentsByEnvParentID groups environments by envParentId, preserving the
// graphTypes order within each parent.
func (g Graph) EnvironmentsByEnvParentID() map[string][]Obj {
	out := map[string][]Obj{}
	for _, e := range g.Environments() {
		out[e.EnvParentID] = append(out[e.EnvParentID], e)
	}
	return out
}

// SubEnvironmentsByParentID groups branch environments by parentEnvironmentId.
func (g Graph) SubEnvironmentsByParentID() map[string][]Obj {
	out := map[string][]Obj{}
	for _, e := range g.Environments() {
		if e.IsSub {
			out[e.ParentEnvironmentID] = append(out[e.ParentEnvironmentID], e)
		}
	}
	return out
}

// EnvName mirrors graph.getEnvironmentName.
func (g Graph) EnvName(environmentID string) string {
	if e, ok := g[environmentID]; ok && e.Type == "environment" {
		if e.IsSub {
			return e.SubName
		}
		if role, ok := g[e.EnvironmentRoleID]; ok {
			return role.Name
		}
		return e.SubName
	}
	return ""
}

// FindEnvironment mirrors lib/envs.ts findEnvironment: name (case-insensitive),
// default role name, env id, or environment role id.
func (g Graph) FindEnvironment(envParentID, arg string) *Obj {
	for _, e := range g.EnvironmentsByEnvParentID()[envParentID] {
		name := g.EnvName(e.ID)
		role, _ := g[e.EnvironmentRoleID]
		if equalFold(name, arg) ||
			(!e.IsSub && role.DefaultName != "" && equalFold(role.DefaultName, arg)) ||
			e.ID == arg ||
			(e.EnvironmentRoleID != "" && e.EnvironmentRoleID == arg) {
			copy := e
			return &copy
		}
	}
	return nil
}

// AppRoleForUser mirrors graph.getAppRoleForUserOrInvitee for user accounts.
func (g Graph) AppRoleForUser(appID, userID string) *Obj {
	user := g.OrgUser(userID)
	if user == nil {
		return nil
	}
	role, ok := g[user.OrgRoleID]
	if !ok || role.Type != "orgRole" {
		return nil
	}
	if role.AutoAppRoleID != "" {
		if appRole, ok := g[role.AutoAppRoleID]; ok && appRole.Type == "appRole" {
			copy := appRole
			return &copy
		}
	}
	for _, grant := range g.ordered(TypeAppUserGrant) {
		if grant.UserID == userID && grant.AppID == appID &&
			grant.DeletedAt == 0 && grant.AppRoleID != "" {
			if appRole, ok := g[grant.AppRoleID]; ok && appRole.Type == "appRole" {
				copy := appRole
				return &copy
			}
		}
	}
	// Group-based grant (getAppUserGroupAssoc); the assoc itself may be
	// deleted, in which case TS ignores it.
	if assoc := g.AppUserGroupAssoc(appID, userID); assoc != nil && assoc.DeletedAt == 0 && assoc.AppRoleID != "" {
		if appRole, ok := g[assoc.AppRoleID]; ok && appRole.Type == "appRole" {
			copy := appRole
			return &copy
		}
	}
	return nil
}

// defaultOrgBasicPermissions and defaultOrgAdminPermissions mirror
// Rbac.DEFAULT_ORG_BASIC_USER_PERMISSIONS / DEFAULT_ORG_ADMIN_PERMISSIONS.
// Org Owner is all org permissions (Rbac.DEFAULT_ORG_OWNER_PERMISSIONS).
var defaultOrgBasicPermissions = map[string]bool{
	"apps_read_permitted":                     true,
	"org_invite_users_to_permitted_apps":      true,
	"org_create_cli_users_for_permitted_apps": true,
	"org_approve_devices_for_permitted":       true,
	"blocks_write_envs_permitted":             true,
	"blocks_manage_connections_permitted":     true,
	"org_generate_recovery_key":               true,
}

var defaultOrgAdminPermissions = func() map[string]bool {
	perms := map[string]bool{}
	for p := range defaultOrgBasicPermissions {
		perms[p] = true
	}
	for _, p := range []string{
		"apps_create", "apps_delete", "blocks_create", "blocks_read_all",
		"blocks_rename", "blocks_manage_settings", "blocks_write_envs_all",
		"blocks_delete", "blocks_manage_environments", "org_manage_users",
		"org_manage_user_devices", "org_manage_cli_users", "org_read_logs",
		"org_manage_app_roles", "org_manage_teams", "org_manage_app_groups",
		"org_manage_block_groups", "org_manage_environment_roles",
	} {
		perms[p] = true
	}
	return perms
}()

// OrgPermissions mirrors graph.getOrgPermissions.
func (g Graph) OrgPermissions(orgRoleID string) map[string]bool {
	return g.orgPermissions(orgRoleID, map[string]bool{})
}

func (g Graph) orgPermissions(orgRoleID string, seen map[string]bool) map[string]bool {
	role, ok := g[orgRoleID]
	if !ok || role.Type != "orgRole" || seen[orgRoleID] {
		return map[string]bool{}
	}
	seen[orgRoleID] = true
	if role.IsDefault {
		switch role.DefaultName {
		case "Org Owner":
			return allPermissions()
		case "Org Admin":
			return defaultOrgAdminPermissions
		default:
			return defaultOrgBasicPermissions
		}
	}
	perms := map[string]bool{}
	for _, p := range role.Permissions {
		perms[p] = true
	}
	if role.ExtendsRoleID != "" {
		parent := g.orgPermissions(role.ExtendsRoleID, seen)
		perms = make(map[string]bool, len(parent))
		for p, v := range parent {
			perms[p] = v
		}
		for _, p := range role.RemovePermissions {
			delete(perms, p)
		}
	}
	for _, p := range role.AddPermissions {
		perms[p] = true
	}
	return perms
}

// HasOrgPermission mirrors authz.hasOrgPermission for the checks in this task.
func (g Graph) HasOrgPermission(userID, permission string) bool {
	user := g.OrgUser(userID)
	if user == nil || user.DeactivatedAt != 0 || user.DeletedAt != 0 {
		return false
	}
	return g.OrgPermissions(user.OrgRoleID)[permission]
}

// allPermissions is Rbac.DEFAULT_ORG_OWNER_PERMISSIONS (every org permission).
func allPermissions() map[string]bool {
	perms := map[string]bool{}
	for _, p := range []string{
		"org_rename", "org_manage_settings", "org_manage_auth_settings",
		"org_manage_billing", "org_manage_users", "org_manage_user_devices",
		"org_invite_users_to_permitted_apps", "org_approve_devices_for_permitted",
		"org_manage_cli_users", "org_create_cli_users_for_permitted_apps",
		"org_manage_app_roles", "org_manage_org_roles",
		"org_manage_environment_roles", "org_manage_teams",
		"org_manage_app_groups", "org_manage_block_groups", "org_read_logs",
		"org_manage_firewall", "org_generate_recovery_key", "org_clear_tokens",
		"org_archive_import_export", "org_manage_integrations", "org_delete",
		"apps_create", "apps_delete", "apps_read_permitted",
		"blocks_create", "blocks_read_all", "blocks_rename",
		"blocks_manage_settings", "blocks_write_envs_all",
		"blocks_write_envs_permitted", "blocks_manage_connections_permitted",
		"blocks_manage_environments", "blocks_delete",
		"self_hosted_upgrade", "self_hosted_manage_host",
		"self_hosted_read_host_logs",
	} {
		perms[p] = true
	}
	return perms
}

// FindUser mirrors lib/args.ts findUser for log actor labels.
func (g Graph) FindUser(emailOrID string) *Obj {
	if o, ok := g[emailOrID]; ok && o.Type == "orgUserDevice" {
		if user := g.OrgUser(o.UserID); user != nil {
			return user
		}
	}
	for _, o := range g {
		if o.Type == "orgUser" && (o.Email == emailOrID || o.ID == emailOrID) {
			copy := o
			return &copy
		}
		if o.Type == "cliUser" && (o.Name == emailOrID || o.ID == emailOrID) {
			copy := o
			return &copy
		}
	}
	return nil
}

// LogActions flattens loggedActionsWithTransactionIds into the individual
// LoggedAction raw objects, preserving the core's JSON key order and page
// accumulation semantics.
func (s *State) LogActions() []json.RawMessage {
	out := []json.RawMessage{}
	for _, txnRaw := range s.LoggedActionsWithTxnIDs {
		var pair []json.RawMessage
		if err := json.Unmarshal(txnRaw, &pair); err != nil || len(pair) < 2 {
			continue
		}
		var actions []json.RawMessage
		if err := json.Unmarshal(pair[1], &actions); err != nil {
			continue
		}
		out = append(out, actions...)
	}
	return out
}

// EnvVariables returns the ordered raw variables object for an environment and
// its raw inherits object. It merges meta keys that the env part lacks by
// parsing and re-encoding only when necessary; the common case returns the
// core's exact bytes.
func (s *State) EnvVariables(environmentID string) (variables, inherits json.RawMessage) {
	env := s.Envs[environmentID+"||env"].Env
	meta := s.Envs[environmentID+"||meta"].Env
	inheritsBlob := s.Envs[environmentID+"||inherits"].Env

	inherits = json.RawMessage("{}")
	if len(inheritsBlob) > 0 {
		var parsed struct {
			Inherits json.RawMessage `json:"inherits"`
		}
		if json.Unmarshal(inheritsBlob, &parsed) == nil && len(parsed.Inherits) > 0 {
			inherits = parsed.Inherits
		}
	}

	if len(env) == 0 || string(env) == "null" {
		env = json.RawMessage("{}")
	}
	// Meta-only keys (e.g. undefined variables) are rare in the read fixtures;
	// include them when present so the object is complete.
	if len(meta) > 0 {
		var metaObj struct {
			Variables map[string]json.RawMessage `json:"variables"`
		}
		var envObj map[string]json.RawMessage
		if json.Unmarshal(meta, &metaObj) == nil && json.Unmarshal(env, &envObj) == nil {
			added := false
			for k := range metaObj.Variables {
				if _, ok := envObj[k]; !ok {
					added = true
					break
				}
			}
			if added {
				merged := make(map[string]json.RawMessage, len(envObj)+len(metaObj.Variables))
				for k, v := range envObj {
					merged[k] = v
				}
				for k, v := range metaObj.Variables {
					if _, ok := merged[k]; !ok {
						merged[k] = v
					}
				}
				if encoded, err := json.Marshal(merged); err == nil {
					env = encoded
				}
			}
		}
	}
	return env, inherits
}

// EnvCell is Client.Env.EnvWithMetaCell.
type EnvCell struct {
	Val                   *string `json:"val"`
	InheritsEnvironmentID string  `json:"inheritsEnvironmentId"`
	IsEmpty               bool    `json:"isEmpty"`
	IsUndefined           bool    `json:"isUndefined"`
}

// EnvCells decodes an environment's variables into cells plus the ordered key
// list (decoded JSON maps lose order, so ordering is recovered from raw bytes).
func (s *State) EnvCells(environmentID string) (map[string]EnvCell, []string, json.RawMessage) {
	raw, inherits := s.EnvVariables(environmentID)
	cells := map[string]EnvCell{}
	if err := json.Unmarshal(raw, &cells); err != nil {
		cells = map[string]EnvCell{}
	}
	keys := orderedJSONKeys(raw)
	return cells, keys, inherits
}

// orderedJSONKeys returns the top-level object keys of a raw JSON object in
// document order.
func orderedJSONKeys(raw json.RawMessage) []string {
	keys := []string{}
	dec := json.NewDecoder(bytesReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return keys
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return keys
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return keys
		}
		key, _ := keyTok.(string)
		keys = append(keys, key)
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return keys
		}
	}
	return keys
}

// ChangesetsNeedFetch mirrors lib/client/envs.ts changesetsNeedFetch.
func (s *State) ChangesetsNeedFetch(envParentID string) bool {
	envParent, ok := s.Graph[envParentID]
	if !ok {
		return false
	}
	fetchedAt := s.ChangesetsFetchedAt[envParentID]
	updatedAt := envParent.EnvsOrLocalsUpdatedAt
	if updatedAt == 0 {
		return false
	}
	return fetchedAt == 0 || updatedAt > fetchedAt
}

// EnvChangesets returns changesets for one environment, sorted oldest first,
// with actions filtered to the environment (lib/client/versions.ts
// getChangesets).
func (s *State) EnvChangesets(envParentID, environmentID string, entryKeys []string) []Changeset {
	blob, ok := s.Changesets[environmentID]
	if !ok || blob.Changesets == nil {
		return nil
	}
	out := make([]Changeset, 0, len(blob.Changesets))
	for _, c := range blob.Changesets {
		actions := make([]ChangesetAction, 0, len(c.Actions))
		for _, action := range c.Actions {
			if action.Meta.EnvParentID != envParentID ||
				action.Meta.EnvironmentID != environmentID {
				continue
			}
			if len(entryKeys) > 0 {
				found := false
				for _, key := range action.Meta.EntryKeys {
					for _, want := range entryKeys {
						if key == want {
							found = true
							break
						}
					}
				}
				if !found {
					continue
				}
			}
			actions = append(actions, action)
		}
		if len(actions) == 0 {
			continue
		}
		c.Actions = actions
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}
