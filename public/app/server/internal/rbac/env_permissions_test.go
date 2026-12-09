package rbac

import (
	"reflect"
	"testing"
)

// The expected arrays below are the verbatim output of the TS constants in
// core/types/rbac/permissions.ts (ENV_READ_PERMISSIONS, SUB_ENV_*, ENVIRONMENT_*),
// dumped with ts-node — this test is the transcription check.
func TestEnvPermissionTablesMatchTS(t *testing.T) {
	readWrite := []string{"read", "read_inherits", "read_meta", "read_history", "write",
		"read_branches", "read_branches_inherits", "read_branches_meta", "read_branches_history"}
	devops := append(append([]string{}, readWrite...), "write_branches")

	checks := map[string][]string{
		"AllEnvWritePermissions":  {"write", "write_branches"},
		"AllEnvReadPermissions":   {"read", "read_inherits", "read_meta", "read_history", "read_branches", "read_branches_inherits", "read_branches_meta", "read_branches_history"},
		"AllEnvPermissions":       {"write", "write_branches", "read", "read_inherits", "read_meta", "read_history", "read_branches", "read_branches_inherits", "read_branches_meta", "read_branches_history"},
		"EnvReadWritePermissions": readWrite,
		"EnvDevopsPermissions":    devops,
		"EnvFullPermissions":      devops,
		"EnvMetaOnlyPermissions":  {"read_inherits", "read_meta", "read_branches_inherits", "read_branches_meta"},
	}
	actual := map[string][]string{
		"AllEnvWritePermissions":  AllEnvWritePermissions,
		"AllEnvReadPermissions":   AllEnvReadPermissions,
		"AllEnvPermissions":       AllEnvPermissions,
		"EnvReadWritePermissions": EnvReadWritePermissions,
		"EnvDevopsPermissions":    EnvDevopsPermissions,
		"EnvFullPermissions":      EnvFullPermissions,
		"EnvMetaOnlyPermissions":  EnvMetaOnlyPermissions,
	}
	for name, want := range checks {
		if !reflect.DeepEqual(actual[name], want) {
			t.Errorf("%s = %v, want %v", name, actual[name], want)
		}
	}

	byRole := map[string]map[string][]string{
		"Developer": {"Development": readWrite, "Staging": readWrite,
			"Production": {"read_inherits", "read_meta", "read_branches_inherits", "read_branches_meta"}},
		"DevOps": {"Development": devops, "Staging": devops, "Production": devops},
	}
	if len(EnvPermissionsByDefaultRole) != len(byRole) {
		t.Fatalf("default-role table has %d roles, want %d", len(EnvPermissionsByDefaultRole), len(byRole))
	}
	for role, wantEnvs := range byRole {
		for envRole, want := range wantEnvs {
			if got := EnvPermissionsByDefaultRole[role][envRole]; !reflect.DeepEqual(got, want) {
				t.Errorf("%s/%s = %v, want %v", role, envRole, got, want)
			}
		}
	}
}
