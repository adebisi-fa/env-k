package coreproc

import (
	"encoding/json"
	"fmt"
)

// PendingAction is the part of Client.Action.PendingEnvUpdateAction the read
// layer needs: the RFC-6902 diffs from the current EnvWithMeta to the pending
// value.
type PendingAction struct {
	Diffs json.RawMessage
}

// PendingEnvAction is one queued pending environment update with the meta the
// write commands filter on.
type PendingEnvAction struct {
	EnvParentID   string
	EnvironmentID string
	EntryKeys     []string
	Diffs         json.RawMessage
}

// PendingEnvActions returns every queued pending env update in core order.
func (s *State) PendingEnvActions() []PendingEnvAction {
	out := []PendingEnvAction{}
	for _, raw := range s.PendingEnvUpdates {
		var action struct {
			Payload struct {
				Diffs json.RawMessage `json:"diffs"`
			} `json:"payload"`
			Meta struct {
				EnvParentID   string   `json:"envParentId"`
				EnvironmentID string   `json:"environmentId"`
				EntryKeys     []string `json:"entryKeys"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(raw, &action); err != nil {
			continue
		}
		out = append(out, PendingEnvAction{
			EnvParentID:   action.Meta.EnvParentID,
			EnvironmentID: action.Meta.EnvironmentID,
			EntryKeys:     action.Meta.EntryKeys,
			Diffs:         action.Payload.Diffs,
		})
	}
	return out
}

// PendingUpdates returns the pending env actions for one environment, in the
// order the core process queued them.
func (s *State) PendingUpdates(envParentID, environmentID string) []PendingAction {
	out := []PendingAction{}
	for _, raw := range s.PendingEnvUpdates {
		var action struct {
			Payload struct {
				Diffs json.RawMessage `json:"diffs"`
			} `json:"payload"`
			Meta struct {
				EnvParentID   string `json:"envParentId"`
				EnvironmentID string `json:"environmentId"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(raw, &action); err != nil {
			continue
		}
		if action.Meta.EnvParentID != envParentID || action.Meta.EnvironmentID != environmentID {
			continue
		}
		out = append(out, PendingAction{Diffs: action.Payload.Diffs})
	}
	return out
}

// EnvDoc builds the generic EnvWithMeta document getPending applies patches to:
// {"variables": <ordered env object>, "inherits": <inherits object>}.
func EnvDoc(variables, inherits json.RawMessage) (map[string]any, error) {
	doc := map[string]any{}
	var vars map[string]any
	if len(variables) > 0 && string(variables) != "null" {
		if err := json.Unmarshal(variables, &vars); err != nil {
			return nil, fmt.Errorf("decoding env variables: %w", err)
		}
	}
	if vars == nil {
		vars = map[string]any{}
	}
	var inh map[string]any
	if len(inherits) > 0 && string(inherits) != "null" {
		if err := json.Unmarshal(inherits, &inh); err != nil {
			return nil, fmt.Errorf("decoding env inherits: %w", err)
		}
	}
	if inh == nil {
		inh = map[string]any{}
	}
	doc["variables"] = vars
	doc["inherits"] = inh
	return doc, nil
}

// DocVariables returns the variables object of an EnvWithMeta document.
func DocVariables(doc map[string]any) map[string]any {
	vars, _ := doc["variables"].(map[string]any)
	if vars == nil {
		vars = map[string]any{}
	}
	return vars
}
