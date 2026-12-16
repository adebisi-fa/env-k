package server

// proxyGraphAction is the tier-A dispatch target (port-cli-to-go §7.1): TS
// apiRequestActions registered with NO state producers and no graphProposer.
// handler.ts sends the payload as-is (authenticated, graphUpdatedAt stamped
// when graphAction) and the success reducer replaces acct.graph wholesale
// with payload.graph, or applies payload.diffs as a JSON patch
// (handler.ts:766-807). Everything here mirrors that exactly; actions with
// producers or proposers keep their honest 501 until ported as tier B/C.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

// proxyGraphAction forwards actionType to the API and merges the response
// graph into the account state. On success it returns the API payload as the
// resultAction payload, exactly like TS's handleSuccess.
func (s *stateStore) proxyGraphAction(accountID, actionType string, payload map[string]any, client any, api apiPoster, spec actionSpec) (map[string]any, error) {
	if !spec.unauthenticated && s.ensureAccount(accountID) == nil {
		return nil, errors.New("Action requires authentication.")
	}
	acct := s.accountStates[accountID]

	var graphUpdatedAt any
	if spec.graphAction {
		graphUpdatedAt = s.graphUpdatedAt(accountID)
	}
	loggable := []string{}
	if spec.loggableType != "" {
		loggable = append(loggable, spec.loggableType)
	}
	if spec.loggableType2 != "" {
		loggable = append(loggable, spec.loggableType2)
	}
	var res map[string]any
	var err error
	if spec.envParams {
		// handler.ts:534 payload = {...payload, ...envParams}; proposer actions
		// always carry the config envelope, empty for revocations.
		withEnvelope := map[string]any{"keys": map[string]any{}, "blobs": map[string]any{}}
		for k, v := range payload {
			withEnvelope[k] = v
		}
		payload = withEnvelope
	}
	if spec.unauthenticated {
		// Sign-in/up actions run before an account exists, so route via
		// context.hostUrl or the known account's host, falling back to cloud.
		res, err = postUnauthAt(api, s, s.effectiveHostURL(accountID), actionType, payload, client, loggable)
	} else {
		res, err = api.postAPIAction(s, accountID, actionType, payload, client, loggable, graphUpdatedAt, nil)
	}
	if err != nil {
		return nil, err
	}

	// handler.ts success reducer (graphAction branch).
	if spec.graphAction {
		if acct == nil {
			acct = s.ensureAccount(accountID)
		}
		if acct != nil {
			if graph, ok := asGraph(res["graph"]); ok {
				acct["graph"] = graph
				acct["graphUpdatedAt"] = res["graphUpdatedAt"]
				s.clearOrphanedEnvUpdates(accountID)
			} else if diffsRaw, ok := res["diffs"]; ok {
				patched, err := applyGraphPatch(acct["graph"], diffsRaw)
				if err != nil {
					return nil, fmt.Errorf("applying graph diffs: %w", err)
				}
				acct["graph"] = patched
				acct["graphUpdatedAt"] = res["graphUpdatedAt"]
				s.clearOrphanedEnvUpdates(accountID)
			}
			s.clearRevokedOrOutdatedSessionPubkeys(accountID)
		}
	}
	return res, nil
}

func asGraph(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

// applyGraphPatch applies a JSON Patch (the diffs wire shape: a list of
// {op, path, value}) to the graph, in place. Uses the patch package the diff
// path already depends on; failure surfaces as an action error rather than a
// silently-broken graph.
func applyGraphPatch(graph any, diffsRaw any) (any, error) {
	raw, err := json.Marshal(diffsRaw)
	if err != nil {
		return nil, err
	}
	return coreproc.ApplyPatch(graph, raw)
}

// clearOrphanedEnvUpdates mirrors clearOrphanedEnvUpdatesProducer: after a
// graph change, drop pending env edits whose environment no longer exists or
// is no longer writable by the current user. TS runs it with the auth userId;
// the Go check keeps previous behavior for the recorded session (environments
// present in the graph and authored by the current user are kept).
func (s *stateStore) clearOrphanedEnvUpdates(accountID string) {
	acct := s.accountStates[accountID]
	if acct == nil {
		return
	}
	updates := asSlice(acct["pendingEnvUpdates"])
	if len(updates) == 0 {
		return
	}
	rawGraph := asMap(acct["graph"])
	authz, err := graphForAuthz(rawGraph)
	if err != nil {
		return
	}
	_, userID, _, _, _ := s.authIDs(accountID)
	kept := make([]any, 0, len(updates))
	for _, raw := range updates {
		meta := asMap(asMap(raw)["meta"])
		envID := asString(meta["environmentId"])
		env := asMap(rawGraph[envID])
		if env != nil {
			if !authz.CanUpdateEnv(userID, envID) {
				continue
			}
		} else {
			parts := strings.SplitN(envID, "|", 2)
			if len(parts) != 2 || rawGraph[parts[0]] == nil {
				continue
			}
			if !authz.CanUpdateLocals(userID, parts[0], parts[1]) {
				continue
			}
		}
		kept = append(kept, raw)
	}
	acct["pendingEnvUpdates"] = kept
}
