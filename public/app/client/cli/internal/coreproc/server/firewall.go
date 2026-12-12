package server

// Firewall settings carried by OrgArchiveV1 and reapplied on import
// (org_import_export.ts updateFirewallSettings).

import "fmt"

// mappedFirewallRoles remaps archive environment-role ids to target ids and
// drops entries that do not map.
func mappedFirewallRoles(raw any, idMap map[string]string) map[string]any {
	out := map[string]any{}
	for archiveRoleID, value := range asMap(raw) {
		if value == nil {
			continue
		}
		targetID := idMap[archiveRoleID]
		if targetID == "" {
			continue
		}
		out[targetID] = value
	}
	return out
}

// applyImportedFirewall sends org/app firewall settings after role ids are
// known (custom roles are created late in the import).
func (s *stateStore) applyImportedFirewall(accountID string, archive map[string]any, idMap map[string]string, orgSettingsNeedUpdate bool, client any, api apiPoster) error {
	org := asMap(archive["org"])
	if ips := mappedFirewallRoles(org["environmentRoleIpsAllowed"], idMap); orgSettingsNeedUpdate && len(ips) > 0 {
		if err := s.importProxy(accountID, "envkey/api/SET_ORG_ALLOWED_IPS",
			map[string]any{"environmentRoleIpsAllowed": ips}, client, api); err != nil {
			return err
		}
	}
	for _, archiveApp := range archiveList(archive, "apps") {
		appID := idMap[asString(archiveApp["id"])]
		if appID == "" {
			continue
		}
		ips := mappedFirewallRoles(archiveApp["environmentRoleIpsAllowed"], idMap)
		strategies := mappedFirewallRoles(archiveApp["environmentRoleIpsMergeStrategies"], idMap)
		if len(ips) == 0 && len(strategies) == 0 {
			continue
		}
		payload := map[string]any{"id": appID}
		if len(ips) > 0 {
			payload["environmentRoleIpsAllowed"] = ips
		}
		if len(strategies) > 0 {
			payload["environmentRoleIpsMergeStrategies"] = strategies
		}
		if err := s.importProxy(accountID, "envkey/api/SET_APP_ALLOWED_IPS", payload, client, api); err != nil {
			return fmt.Errorf("import app firewall: %w", err)
		}
	}
	return nil
}
