package rbac

// Environment permission tables — mirrors the ENV_* constants in
// core/types/rbac/permissions.ts (verified array-for-array against the TS).
// Set membership is what matters downstream, so declaration order is kept for
// readability only.

var envReadPermissions = []string{"read", "read_inherits", "read_meta", "read_history"}
var subEnvReadPermissions = []string{
	"read_branches", "read_branches_inherits", "read_branches_meta",
	"read_branches_history",
}
var envWritePermissions = []string{"write"}
var subEnvWritePermissions = []string{"write_branches"}

// AllEnvWritePermissions is Object.keys(environmentWritePermissions).
var AllEnvWritePermissions = concat(envWritePermissions, subEnvWritePermissions)

// AllEnvReadPermissions is Object.keys(environmentReadPermissions).
var AllEnvReadPermissions = concat(envReadPermissions, subEnvReadPermissions)

// AllEnvPermissions is Object.keys(environmentPermissions) = {...write, ...read}.
var AllEnvPermissions = concat(AllEnvWritePermissions, AllEnvReadPermissions)

// EnvReadWritePermissions = ENV_READ + ENV_WRITE + SUB_ENV_READ.
var EnvReadWritePermissions = concat(envReadPermissions, envWritePermissions, subEnvReadPermissions)

// EnvDevopsPermissions = EnvReadWritePermissions + write_branches.
var EnvDevopsPermissions = concat(EnvReadWritePermissions, subEnvWritePermissions)

// EnvFullPermissions = ENVIRONMENT_FULL_PERMISSIONS.
var EnvFullPermissions = concat(EnvDevopsPermissions)

// EnvMetaOnlyPermissions = ENVIRONMENT_META_ONLY_PERMISSIONS.
var EnvMetaOnlyPermissions = []string{
	"read_inherits", "read_meta", "read_branches_inherits", "read_branches_meta",
}

// EnvPermissionsByDefaultRole mirrors ENVIRONMENT_PERMISSIONS_BY_DEFAULT_ROLE.
// Only Developer and DevOps appear: the Admin / Org Admin / Org Owner app roles
// carry hasFullEnvironmentPermissions and short-circuit before this lookup.
var EnvPermissionsByDefaultRole = map[string]map[string][]string{
	"Developer": {
		"Development": EnvReadWritePermissions,
		"Staging":     EnvReadWritePermissions,
		"Production":  EnvMetaOnlyPermissions,
	},
	"DevOps": {
		"Development": EnvDevopsPermissions,
		"Staging":     EnvDevopsPermissions,
		"Production":  EnvDevopsPermissions,
	},
}

func concat(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}
