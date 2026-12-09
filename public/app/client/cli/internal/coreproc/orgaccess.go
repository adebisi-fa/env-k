package coreproc

// Access-scope construction for grant actions (graph/groups.ts +
// org_access.ts): which users, env parents, and envs a group-based grant can
// affect. The keyset engine consumes only the diff the grant creates, so an
// over-approximated scope is safe (it wraps keys the recipient will need); an
// under-approximation would leave new access without keys.

func idsScope(ids ...string) ScopeSet {
	set := map[string]bool{}
	for _, id := range ids {
		if id != "" {
			set[id] = true
		}
	}
	return ScopeSet{Defined: true, IDs: set}
}

func allScope() ScopeSet { return ScopeSet{Defined: true, All: true} }

// MergeScopes mirrors mergeAccessScopes: "all" wins per field, otherwise the
// sets union. Undefined fields stay undefined.
func MergeScopes(scopes ...OrgAccessScope) OrgAccessScope {
	mergeField := func(get func(OrgAccessScope) ScopeSet) ScopeSet {
		var merged ScopeSet
		for _, scope := range scopes {
			s := get(scope)
			if !s.Defined {
				continue
			}
			if s.All {
				merged = s
				continue
			}
			if merged.All {
				continue
			}
			if !merged.Defined {
				merged = ScopeSet{Defined: true, IDs: map[string]bool{}}
			}
			for id := range s.IDs {
				merged.IDs[id] = true
			}
		}
		return merged
	}
	return OrgAccessScope{
		UserIDs:          mergeField(func(s OrgAccessScope) ScopeSet { return s.UserIDs }),
		DeviceIDs:        mergeField(func(s OrgAccessScope) ScopeSet { return s.DeviceIDs }),
		EnvParentIDs:     mergeField(func(s OrgAccessScope) ScopeSet { return s.EnvParentIDs }),
		EnvironmentIDs:   mergeField(func(s OrgAccessScope) ScopeSet { return s.EnvironmentIDs }),
		KeyableParentIDs: mergeField(func(s OrgAccessScope) ScopeSet { return s.KeyableParentIDs }),
	}
}

// groupMembershipsForGroup mirrors getGroupMembershipsByGroupId.
func (g Graph) groupMembershipsForGroup(groupID string) []Obj {
	var out []Obj
	for _, m := range g.ordered(TypeGroupMembership) {
		if m.GroupID == groupID {
			out = append(out, m)
		}
	}
	return out
}

// OrgAccessScopeForGroupMembership mirrors
// graph.getOrgAccessScopeForGroupMembership.
func (g Graph) OrgAccessScopeForGroupMembership(groupID, objectID string) OrgAccessScope {
	group, ok := g[groupID]
	if !ok || group.Type != TypeGroup {
		return OrgAccessScope{}
	}

	switch group.ObjectType {
	case "orgUser":
		appIDs := map[string]bool{}
		envParentIDs := map[string]bool{}
		for _, aug := range g.ordered(TypeAppUserGroup) {
			if aug.UserGroupID == groupID && aug.DeletedAt == 0 {
				appIDs[aug.AppID] = true
				envParentIDs[aug.AppID] = true
			}
		}
		for _, agug := range g.ordered(TypeAppGroupUserGroup) {
			if agug.UserGroupID != groupID || agug.DeletedAt != 0 {
				continue
			}
			for _, m := range g.groupMembershipsForGroup(agug.AppGroupID) {
				appIDs[m.ObjectID] = true
				envParentIDs[m.ObjectID] = true
			}
		}
		for appID := range appIDs {
			for _, block := range g.ConnectedBlocksForApp(appID) {
				envParentIDs[block.ID] = true
			}
		}
		return OrgAccessScope{
			EnvParentIDs: idsFromMap(envParentIDs),
			UserIDs:      idsScope(objectID),
		}

	case "app":
		userIDs := map[string]bool{}
		envParentIDs := map[string]bool{}
		if objectID != "" {
			envParentIDs[objectID] = true
		}
		for _, agu := range g.ordered(TypeAppGroupUser) {
			if agu.AppGroupID == groupID && agu.DeletedAt == 0 {
				userIDs[agu.UserID] = true
			}
		}
		for _, agug := range g.ordered(TypeAppGroupUserGroup) {
			if agug.AppGroupID != groupID || agug.DeletedAt != 0 {
				continue
			}
			for _, m := range g.groupMembershipsForGroup(agug.UserGroupID) {
				userIDs[m.ObjectID] = true
			}
		}
		for _, agb := range g.ordered(TypeAppGroupBlock) {
			if agb.AppGroupID == groupID && agb.DeletedAt == 0 {
				envParentIDs[agb.BlockID] = true
			}
		}
		for _, agbg := range g.ordered(TypeAppGroupBlockGroup) {
			if agbg.AppGroupID != groupID || agbg.DeletedAt != 0 {
				continue
			}
			for _, m := range g.groupMembershipsForGroup(agbg.BlockGroupID) {
				envParentIDs[m.ObjectID] = true
			}
		}
		return OrgAccessScope{
			EnvParentIDs:     idsFromMap(envParentIDs),
			UserIDs:          idsFromMap(userIDs),
			KeyableParentIDs: allScope(),
		}

	case "block":
		envParentIDs := map[string]bool{}
		if objectID != "" {
			envParentIDs[objectID] = true
		}
		for _, abg := range g.ordered(TypeAppBlockGroup) {
			if abg.BlockGroupID == groupID && abg.DeletedAt == 0 {
				envParentIDs[abg.AppID] = true
			}
		}
		for _, agbg := range g.ordered(TypeAppGroupBlockGroup) {
			if agbg.BlockGroupID != groupID || agbg.DeletedAt != 0 {
				continue
			}
			for _, m := range g.groupMembershipsForGroup(agbg.AppGroupID) {
				envParentIDs[m.ObjectID] = true
			}
		}
		return OrgAccessScope{
			EnvParentIDs:     idsFromMap(envParentIDs),
			UserIDs:          allScope(),
			KeyableParentIDs: allScope(),
		}
	}
	return OrgAccessScope{}
}

// OrgAccessScopeForGroupMembers mirrors
// graph.getOrgAccessScopeForGroupMembers (includeConnectedBlocks only affects
// app groups).
func (g Graph) OrgAccessScopeForGroupMembers(groupID string, includeConnectedBlocks bool) OrgAccessScope {
	group, ok := g[groupID]
	if !ok || group.Type != TypeGroup {
		return OrgAccessScope{}
	}
	var objectIDs []string
	for _, m := range g.groupMembershipsForGroup(groupID) {
		objectIDs = append(objectIDs, m.ObjectID)
	}

	var base OrgAccessScope
	if group.ObjectType == "orgUser" {
		base = OrgAccessScope{UserIDs: idsScope(objectIDs...)}
	} else if group.ObjectType == "app" && includeConnectedBlocks {
		ids := append([]string{}, objectIDs...)
		for _, appID := range objectIDs {
			for _, block := range g.ConnectedBlocksForApp(appID) {
				ids = append(ids, block.ID)
			}
		}
		base = OrgAccessScope{EnvParentIDs: idsScope(ids...)}
	} else {
		base = OrgAccessScope{EnvParentIDs: idsScope(objectIDs...)}
	}
	return MergeScopes(base, g.OrgAccessScopeForGroupMembership(groupID, ""))
}

func idsFromMap(m map[string]bool) ScopeSet {
	out := ScopeSet{Defined: true, IDs: map[string]bool{}}
	for id, present := range m {
		if present {
			out.IDs[id] = true
		}
	}
	return out
}

// NewIDsScope builds a defined scope set from ids (exported for the server's
// grant actions).
func NewIDsScope(ids ...string) ScopeSet { return idsScope(ids...) }

// AllScope is the "all" scope set.
func AllScope() ScopeSet { return allScope() }
