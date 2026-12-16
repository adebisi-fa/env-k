package server

// SET_ACCOUNT_HOST: repoint one stored account at a different API host without
// touching its identity material. This is the client-side half of a server
// migration (for example TypeScript community API -> Go envk-server): the local
// device key, account privkey, token, user/org/device ids and trust roots all
// stay on disk, and the next API-backed action is sent to the new origin.
//
// Fork-local action: TypeScript has no equivalent, so it is registered only in
// this port. CLI-key accounts are rejected: their host is embedded in the key
// itself, so a new key must be issued on the target server instead.

import (
	"errors"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

const actionSetAccountHost = "envkey/client/SET_ACCOUNT_HOST"

// setAccountHost clears every account-state field that was fetched from the
// old host. Pending local work (env updates, invites) and import archives are
// kept: they are local intent, not remote cache.
func (s *stateStore) setAccountHost(accountID, host string) (map[string]any, error) {
	auth := s.auth(accountID)
	if auth == nil {
		if cliAccounts, _ := s.proc["cliKeyAccounts"].(map[string]any); cliAccounts != nil {
			if _, ok := cliAccounts[sha256Sum([]byte(accountID))]; ok {
				return nil, errors.New("CLI-key accounts embed their host in the key; issue a new key on the target server")
			}
		}
		return nil, errors.New("account not found")
	}
	normalized, err := coreproc.NormalizeHost(host)
	if err != nil {
		return nil, err
	}
	oldHost := asString(auth["hostUrl"])
	if oldHost == normalized {
		return map[string]any{
			"accountId":  accountID,
			"orgName":    asString(auth["orgName"]),
			"oldHostUrl": oldHost,
			"hostUrl":    normalized,
			"changed":    false,
		}, nil
	}
	auth["hostUrl"] = normalized

	if acct := s.accountStates[accountID]; acct != nil {
		for _, key := range []string{
			"graph", "graphUpdatedAt", "signedTrustedRoot", "trustedRoot",
			"trustedSessionPubkeys", "envs", "changesets",
			"envsFetchedAt", "changesetsFetchedAt",
			"fetchSessionError", "fetchSessionNotModified",
			"isFetchingSession", "isRefreshingSession", "refreshSessionQueued",
			"isProcessingRootPubkeyReplacements", "processRootPubkeyReplacementsError",
			"isProcessingRevocationRequests", "processRevocationRequestError",
			"orgStats", "fetchEnvsErrors", "fetchChangesetsErrors",
			"isReencrypting", "isReencryptingEnvs", "reencryptEnvsErrors",
			"isUpdatingEnvs", "updateEnvsErrors",
			"isFetchingEnvs", "isFetchingChangesets",
			"isDispatchingSerialAction",
		} {
			delete(acct, key)
		}
	}
	return map[string]any{
		"accountId":  accountID,
		"orgName":    asString(auth["orgName"]),
		"oldHostUrl": oldHost,
		"hostUrl":    normalized,
		"changed":    true,
	}, nil
}
