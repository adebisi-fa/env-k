package coreproc

// Fixture gate for the key-distribution engine (task 7.3b). The expected
// values come from the real TS implementation via
// scripts/parity/gen_keyset_fixtures.sh — this test proves the Go port
// computes the identical key set (which devices must hold which config
// parts), including group-based app/block connections.

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"
)

type keySetFixture struct {
	Now               int64                          `json:"now"`
	Graph             json.RawMessage                `json:"graph"`
	Scopes            map[string]json.RawMessage     `json:"scopes"`
	GroupScopes       map[string]any                 `json:"groupScopes"`
	AccessPermissions map[string]map[string][]string `json:"accessPermissions"`
	Current           map[string]any                 `json:"current"`
	GrantDiff         map[string]any                 `json:"grantDiff"`
	RevocationDiff    map[string]any                 `json:"revocationDiff"`
}

func loadKeySetFixture(t *testing.T) keySetFixture {
	t.Helper()
	raw, err := os.ReadFile("testdata/keyset_fixtures.json")
	if err != nil {
		t.Fatalf("keyset fixture missing (run scripts/parity/gen_keyset_fixtures.sh): %v", err)
	}
	var fixture keySetFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func parseFixtureScope(t *testing.T, raw json.RawMessage) OrgAccessScope {
	t.Helper()
	var all string
	if err := json.Unmarshal(raw, &all); err == nil {
		if all != "all" {
			t.Fatalf("unexpected scope string %q", all)
		}
		return OrgAccessScope{}
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	parseSet := func(name string) ScopeSet {
		raw, ok := fields[name]
		if !ok {
			return ScopeSet{}
		}
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			if s != "all" {
				t.Fatalf("unexpected %s value %q", name, s)
			}
			return ScopeSet{Defined: true, All: true}
		}
		var ids []string
		if err := json.Unmarshal(raw, &ids); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		set := map[string]bool{}
		for _, id := range ids {
			set[id] = true
		}
		return ScopeSet{Defined: true, IDs: set}
	}
	return OrgAccessScope{
		UserIDs:          parseSet("userIds"),
		DeviceIDs:        parseSet("deviceIds"),
		EnvParentIDs:     parseSet("envParentIds"),
		EnvironmentIDs:   parseSet("environmentIds"),
		KeyableParentIDs: parseSet("keyableParentIds"),
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCurrentEncryptedKeysMatchesTS(t *testing.T) {
	fixture := loadKeySetFixture(t)
	var graph Graph
	if err := json.Unmarshal(fixture.Graph, &graph); err != nil {
		t.Fatal(err)
	}
	if len(graph) == 0 {
		t.Fatal("empty fixture graph")
	}

	for name, rawScope := range fixture.Scopes {
		t.Run(name, func(t *testing.T) {
			scope := parseFixtureScope(t, rawScope)
			got := graph.CurrentEncryptedKeys(scope, fixture.Now, true)
			want, ok := fixture.Current[name]
			if !ok {
				t.Fatalf("no expected value for scope %q", name)
			}
			if gotJSON, wantJSON := mustJSON(t, got), mustJSON(t, want); gotJSON != wantJSON {
				t.Fatalf("keyset mismatch for scope %s\n got: %s\nwant: %s", name, gotJSON, wantJSON)
			}
		})
	}
}

func cloneGraph(t *testing.T, graph Graph) Graph {
	t.Helper()
	raw, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	var cloned Graph
	if err := json.Unmarshal(raw, &cloned); err != nil {
		t.Fatal(err)
	}
	return cloned
}

func TestGrantKeySetDiffMatchesTS(t *testing.T) {
	fixture := loadKeySetFixture(t)
	var graph Graph
	if err := json.Unmarshal(fixture.Graph, &graph); err != nil {
		t.Fatal(err)
	}
	proposed := cloneGraph(t, graph)
	proposed["app-1|user-c"] = Obj{
		Type: TypeAppUserGrant, ID: "app-1|user-c", AppID: "app-1",
		UserID: "user-c", AppRoleID: "approle-admin", CreatedAt: 100,
	}

	current := graph.CurrentEncryptedKeys(OrgAccessScope{}, fixture.Now, true)
	next := proposed.CurrentEncryptedKeys(OrgAccessScope{}, fixture.Now, true)
	got := KeySetDifference(next, current)
	if gotJSON, wantJSON := mustJSON(t, got), mustJSON(t, fixture.GrantDiff); gotJSON != wantJSON {
		t.Fatalf("grant diff mismatch\n got: %s\nwant: %s", gotJSON, wantJSON)
	}
}

func TestRevocationKeySetDiffIsEmpty(t *testing.T) {
	fixture := loadKeySetFixture(t)
	var graph Graph
	if err := json.Unmarshal(fixture.Graph, &graph); err != nil {
		t.Fatal(err)
	}
	revoked := cloneGraph(t, graph)
	delete(revoked, "app-1|user-b")

	current := graph.CurrentEncryptedKeys(OrgAccessScope{}, fixture.Now, true)
	next := revoked.CurrentEncryptedKeys(OrgAccessScope{}, fixture.Now, true)
	got := KeySetDifference(next, current)
	if gotJSON, wantJSON := mustJSON(t, got), mustJSON(t, fixture.RevocationDiff); gotJSON != wantJSON {
		t.Fatalf("revocation diff must be empty\n got: %s\nwant: %s", gotJSON, wantJSON)
	}
}

// normalizeScopeJSON sorts ID arrays so Go map iteration order cannot make the
// comparison flaky (TS Sets preserve insertion order; membership is all that
// matters for scope equality).
func normalizeScopeJSON(t *testing.T, value any) string {
	t.Helper()
	var normalize func(any) any
	normalize = func(v any) any {
		switch typed := v.(type) {
		case map[string]any:
			out := map[string]any{}
			for k, item := range typed {
				out[k] = normalize(item)
			}
			return out
		case []any:
			sorted := append([]any{}, typed...)
			sort.SliceStable(sorted, func(i, j int) bool {
				return mustJSON(t, sorted[i]) < mustJSON(t, sorted[j])
			})
			return sorted
		default:
			return v
		}
	}
	return mustJSON(t, normalize(value))
}

func scopeToFixtureJSON(scope OrgAccessScope) map[string]any {
	out := map[string]any{}
	add := func(name string, s ScopeSet) {
		if !s.Defined {
			return
		}
		if s.All {
			out[name] = "all"
			return
		}
		ids := make([]any, 0, len(s.IDs))
		for id := range s.IDs {
			ids = append(ids, id)
		}
		out[name] = ids
	}
	add("userIds", scope.UserIDs)
	add("deviceIds", scope.DeviceIDs)
	add("envParentIds", scope.EnvParentIDs)
	add("environmentIds", scope.EnvironmentIDs)
	add("keyableParentIds", scope.KeyableParentIDs)
	return out
}

func TestGroupAccessScopesMatchTS(t *testing.T) {
	fixture := loadKeySetFixture(t)
	var graph Graph
	if err := json.Unmarshal(fixture.Graph, &graph); err != nil {
		t.Fatal(err)
	}

	type check struct {
		name string
		got  OrgAccessScope
	}
	checks := []check{
		{"membershipOrgUser", graph.OrgAccessScopeForGroupMembership("group-1", "user-b")},
		{"membershipApp", graph.OrgAccessScopeForGroupMembership("app-group-1", "app-1")},
		{"membershipBlock", graph.OrgAccessScopeForGroupMembership("block-group-1", "block-2")},
		{"membersOrgUser", graph.OrgAccessScopeForGroupMembers("group-1", false)},
		{"membersApp", graph.OrgAccessScopeForGroupMembers("app-group-1", false)},
		{"membersAppBlocks", graph.OrgAccessScopeForGroupMembers("app-group-1", true)},
		{"membersBlock", graph.OrgAccessScopeForGroupMembers("block-group-1", false)},
	}
	for _, c := range checks {
		want, ok := fixture.GroupScopes[c.name]
		if !ok {
			t.Fatalf("no expected group scope %q", c.name)
		}
		if gotJSON, wantJSON := normalizeScopeJSON(t, scopeToFixtureJSON(c.got)), normalizeScopeJSON(t, want); gotJSON != wantJSON {
			t.Fatalf("scope %s mismatch\n got: %s\nwant: %s", c.name, gotJSON, wantJSON)
		}
	}
}

// TestAccessParamsPermissionsMatchesTS: getEnvironmentPermissions with
// invite accessParams (explicit app grants, user-group grants, org-role only)
// must match the TS oracle — this drives the invite/device-grant key wrapping.
func TestAccessParamsPermissionsMatchesTS(t *testing.T) {
	fixture := loadKeySetFixture(t)
	var graph Graph
	if err := json.Unmarshal(fixture.Graph, &graph); err != nil {
		t.Fatal(err)
	}
	cases := map[string]AccessParams{
		"grantDev": {
			OrgRoleID: "role-basic", HasAppUserGrants: true,
			AppUserGrants: []AccessGrant{{AppID: "app-1", AppRoleID: "approle-dev"}},
		},
		"viaUserGroup": {OrgRoleID: "role-basic", UserGroupIDs: []string{"group-1"}},
		"ownerOnly":    {OrgRoleID: "role-owner"},
		"grantAdmin": {
			OrgRoleID: "role-basic", HasAppUserGrants: true,
			AppUserGrants: []AccessGrant{{AppID: "app-1", AppRoleID: "approle-admin"}},
		},
	}
	for caseName, access := range cases {
		expected, ok := fixture.AccessPermissions[caseName]
		if !ok {
			t.Fatalf("fixture has no access case %q", caseName)
		}
		for envID, wantPerms := range expected {
			got := graph.EnvPermissionsForAccess(access, envID)
			gotList := make([]string, 0, len(got))
			for perm := range got {
				gotList = append(gotList, perm)
			}
			sort.Strings(gotList)
			want := append([]string{}, wantPerms...)
			sort.Strings(want)
			if strings.Join(gotList, ",") != strings.Join(want, ",") {
				t.Fatalf("%s/%s: got %v, want %v", caseName, envID, gotList, want)
			}
		}
	}
}
