package cmd

import (
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

// localsEnvID is the composite environment id for a user's local overrides:
// "<envParentId>|<userId>" (lib/envs + graph names).
func localsEnvID(envParentID, userID string) string {
	return envParentID + "|" + userID
}

// findOverrideUser resolves an org user or CLI user by email/name/id.
func findOverrideUser(g coreproc.Graph, arg string) *coreproc.Obj {
	if user := g.FindUser(arg); user != nil {
		return user
	}
	return g.FindCliUser(arg)
}

// overrideEnvDisplayName is the column title for a locals id: the full name of
// the org user, the CLI user's name, or the raw user id (lib/envs.ts).
func overrideEnvDisplayName(g coreproc.Graph, envID string) string {
	parts := strings.SplitN(envID, "|", 2)
	if len(parts) != 2 {
		return envID
	}
	user := g.FindUser(parts[1])
	if user == nil {
		return parts[1]
	}
	if user.Type == coreproc.TypeCliUser {
		return user.Name
	}
	return user.FirstName + " " + user.LastName
}
