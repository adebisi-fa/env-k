package coreproc

// Group-based app/user/block associations (task 7.3b): the TS graph resolves
// app→block connections and app role grants through user groups and app
// groups (core/src/lib/graph/app_blocks.ts, app_users.ts). The key
// distribution engine must see the same set the TS core does, so these live
// next to the authz code and both the permission checks and the keyset use
// them.

import (
	"sort"
	"strconv"
	"strings"
)

// groupIDsForObject is getGroupMembershipsByObjectId()[objectId] → groupIds.
func (g Graph) groupIDsForObject(objectID string) []string {
	var ids []string
	for _, m := range g.ordered(TypeGroupMembership) {
		if m.ObjectID == objectID {
			ids = append(ids, m.GroupID)
		}
	}
	return ids
}

func containsID(list []string, id string) bool {
	for _, item := range list {
		if item == id {
			return true
		}
	}
	return false
}

// bestByRoleOrder sorts assocs by their app role's orderIndex (undefined
// keeps the incoming order, matching R.sortBy on undefined) and returns the
// first.
func (g Graph) bestByRoleOrder(assocs []Obj) *Obj {
	sorted := append([]Obj{}, assocs...)
	sort.SliceStable(sorted, func(i, j int) bool {
		ri, oki := g[sorted[i].AppRoleID]
		rj, okj := g[sorted[j].AppRoleID]
		if !oki || !okj || ri.OrderIndex == nil || rj.OrderIndex == nil {
			return false
		}
		return *ri.OrderIndex < *rj.OrderIndex
	})
	if len(sorted) == 0 {
		return nil
	}
	first := sorted[0]
	return &first
}

// AppUserGroupAssoc mirrors graph.getAppUserGroupAssoc: the user's group
// memberships resolve to an app role through appUserGroup, appGroupUser, or
// appGroupUserGroup (in that precedence order).
func (g Graph) AppUserGroupAssoc(appID, userID string) *Obj {
	userGroupIDs := g.groupIDsForObject(userID)
	appGroupIDs := g.groupIDsForObject(appID)

	var direct []Obj
	for _, aug := range g.ordered(TypeAppUserGroup) {
		if aug.AppID == appID && containsID(userGroupIDs, aug.GroupID) {
			direct = append(direct, aug)
		}
	}
	if best := g.bestByRoleOrder(direct); best != nil {
		return best
	}

	var viaAppGroup []Obj
	for _, agu := range g.ordered(TypeAppGroupUser) {
		if agu.UserID == userID && containsID(appGroupIDs, agu.AppGroupID) {
			viaAppGroup = append(viaAppGroup, agu)
		}
	}
	if best := g.bestByRoleOrder(viaAppGroup); best != nil {
		return best
	}

	var cross []Obj
	for _, agug := range g.ordered(TypeAppGroupUserGroup) {
		if containsID(appGroupIDs, agug.AppGroupID) && containsID(userGroupIDs, agug.UserGroupID) {
			cross = append(cross, agug)
		}
	}
	return g.bestByRoleOrder(cross)
}

// AppBlockGroupAssoc mirrors graph.getAppBlockGroupAssoc: the most general
// (group-to-group) attachment is checked first, app-to-block is handled
// separately by callers.
func (g Graph) AppBlockGroupAssoc(appID, blockID string) *Obj {
	blockGroupIDs := g.groupIDsForObject(blockID)
	appGroupIDs := g.groupIDsForObject(appID)

	for _, abg := range g.ordered(TypeAppBlockGroup) {
		if abg.AppID == appID && containsID(blockGroupIDs, abg.BlockGroupID) {
			copy := abg
			return &copy
		}
	}
	for _, agb := range g.ordered(TypeAppGroupBlock) {
		if agb.BlockID == blockID && containsID(appGroupIDs, agb.AppGroupID) {
			copy := agb
			return &copy
		}
	}
	for _, agbg := range g.ordered(TypeAppGroupBlockGroup) {
		if containsID(appGroupIDs, agbg.AppGroupID) && containsID(blockGroupIDs, agbg.BlockGroupID) {
			copy := agbg
			return &copy
		}
	}
	return nil
}

// blockGroupMembership returns the membership of blockID in groupID.
func (g Graph) blockGroupMembership(blockID, groupID string) *Obj {
	for _, m := range g.ordered(TypeGroupMembership) {
		if m.ObjectID == blockID && m.GroupID == groupID {
			copy := m
			return &copy
		}
	}
	return nil
}

// blockSortVal mirrors getBlockSortVal: appBlock (4) sorts after app/block
// group-to-group attachments (1-3), so more specific connections override
// more general ones.
func (g Graph) blockSortVal(appID, blockID string) int64 {
	order := func(o Obj) int64 {
		if o.OrderIndex != nil {
			return *o.OrderIndex
		}
		return o.CreatedAt
	}
	pad := func(width int, value int64) string {
		s := strconv.FormatInt(value, 10)
		if width < 0 {
			width = 0
		}
		return strings.Repeat("0", width) + s
	}

	digits := ""
	for _, ab := range g.ordered(TypeAppBlock) {
		if ab.AppID == appID && ab.BlockID == blockID && ab.DeletedAt == 0 {
			idx := order(ab)
			digits = "4" + pad(15-len(strconv.FormatInt(idx, 10)), idx)
			break
		}
	}
	if digits == "" {
		assoc := g.AppBlockGroupAssoc(appID, blockID)
		if assoc == nil {
			return -1
		}
		membership := g.blockGroupMembership(blockID, assoc.BlockGroupID)
		idx := order(*assoc)
		switch assoc.Type {
		case TypeAppBlockGroup:
			if membership == nil || membership.OrderIndex == nil {
				return -1
			}
			m := *membership.OrderIndex
			digits = "3" + pad(15-len(strconv.FormatInt(idx, 10))-len(strconv.FormatInt(m, 10)), idx) + strconv.FormatInt(m, 10)
		case TypeAppGroupBlock:
			digits = "2" + pad(15-len(strconv.FormatInt(idx, 10)), idx)
		case TypeAppGroupBlockGroup:
			if membership == nil || membership.OrderIndex == nil {
				return -1
			}
			m := *membership.OrderIndex
			digits = "1" + pad(15-len(strconv.FormatInt(idx, 10))-len(strconv.FormatInt(m, 10)), idx) + strconv.FormatInt(m, 10)
		default:
			return -1
		}
	}
	value, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return -1
	}
	return value
}

// ConnectedBlocksForApp mirrors graph.getConnectedBlocksForApp (appBlock or a
// group attachment), ordered by blockSortVal.
func (g Graph) ConnectedBlocksForApp(appID string) []Obj {
	var blocks []Obj
	for _, block := range g.ordered(TypeBlock) {
		if g.blockSortVal(appID, block.ID) >= 0 {
			blocks = append(blocks, block)
		}
	}
	sort.SliceStable(blocks, func(i, j int) bool {
		return g.blockSortVal(appID, blocks[i].ID) < g.blockSortVal(appID, blocks[j].ID)
	})
	return blocks
}

// ConnectedAppsForBlock mirrors graph.getConnectedAppsForBlock.
func (g Graph) ConnectedAppsForBlock(blockID string) []Obj {
	var apps []Obj
	for _, app := range g.ordered(TypeApp) {
		if g.blockSortVal(app.ID, blockID) >= 0 {
			apps = append(apps, app)
		}
	}
	return apps
}

// environmentCompositeID is environmentCompositeId: the environment role id,
// plus the lowercased sub name for branch environments.
func environmentCompositeID(env Obj) string {
	s := env.EnvironmentRoleID
	if env.IsSub {
		s += "|" + strings.ToLower(env.SubName)
	}
	return s
}

// ConnectedBlockEnvironmentsForApp mirrors
// getConnectedBlockEnvironmentsForApp: for each app environment (optionally
// filtered by id or role), the block environments with the same composite,
// preserving the connected-block order.
func (g Graph) ConnectedBlockEnvironmentsForApp(appID, blockID, environmentID, environmentRoleID string) []Obj {
	byParent := g.EnvironmentsByEnvParentID()
	appEnvironments := byParent[appID]
	if environmentID != "" || environmentRoleID != "" {
		filtered := make([]Obj, 0, len(appEnvironments))
		for _, env := range appEnvironments {
			if (environmentID != "" && env.ID == environmentID) ||
				(environmentRoleID != "" && env.EnvironmentRoleID == environmentRoleID) {
				filtered = append(filtered, env)
			}
		}
		appEnvironments = filtered
	}

	var blockIDs []string
	if blockID != "" {
		blockIDs = []string{blockID}
	} else {
		for _, block := range g.ConnectedBlocksForApp(appID) {
			blockIDs = append(blockIDs, block.ID)
		}
	}
	blockIndex := map[string]int{}
	var blockEnvironments []Obj
	for i, id := range blockIDs {
		blockIndex[id] = i
		blockEnvironments = append(blockEnvironments, byParent[id]...)
	}

	byComposite := map[string][]Obj{}
	for _, env := range blockEnvironments {
		composite := environmentCompositeID(env)
		byComposite[composite] = append(byComposite[composite], env)
	}

	var connected []Obj
	for _, appEnv := range appEnvironments {
		composite := environmentCompositeID(appEnv)
		matches := byComposite[composite]
		if appEnv.IsSub && len(matches) == 0 {
			if parent, ok := g[appEnv.ParentEnvironmentID]; ok {
				matches = byComposite[environmentCompositeID(parent)]
			}
		}
		connected = append(connected, matches...)
	}

	sort.SliceStable(connected, func(i, j int) bool {
		return blockIndex[connected[i].EnvParentID] < blockIndex[connected[j].EnvParentID]
	})
	return connected
}

// ActiveGraph mirrors graph.getActiveGraph: objects without deletedAt.
func (g Graph) ActiveGraph() Graph {
	out := make(Graph, len(g))
	for id, obj := range g {
		if obj.DeletedAt == 0 {
			out[id] = obj
		}
	}
	return out
}
