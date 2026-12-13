package coreproc

import (
	"encoding/json"
	"reflect"
	"testing"
)

func versionAction(t *testing.T, diffs, reverse string, keys ...string) ChangesetAction {
	t.Helper()
	return versionActionFor(t, "a1", "e1", diffs, reverse, keys...)
}

func versionActionFor(t *testing.T, envParentID, environmentID, diffs, reverse string, keys ...string) ChangesetAction {
	t.Helper()
	var action ChangesetAction
	action.Type = "envkey/client/UPDATE_ENTRY_VAL"
	action.Payload.Diffs = json.RawMessage(diffs)
	action.Payload.Reverse = json.RawMessage(reverse)
	action.Meta.EnvParentID = envParentID
	action.Meta.EnvironmentID = environmentID
	action.Meta.EntryKeys = keys
	return action
}

// versionsTestState mirrors the committed history used by the TS version
// fixtures: two entries added in c1, B changed in c2, then A removed and C
// added in c3.
func versionsTestState(t *testing.T) *State {
	t.Helper()
	return &State{
		Changesets: map[string]ChangesetsBlob{
			"e1": {Key: "k", Changesets: []Changeset{
				{
					ID: "c1", CreatedAt: 10, CreatedByID: "u1",
					Actions: []ChangesetAction{
						versionAction(t,
							`[{"op":"add","path":"/variables/A","value":{"val":"1"}}]`,
							`[{"op":"remove","path":"/variables/A"}]`, "A"),
						versionAction(t,
							`[{"op":"add","path":"/variables/B","value":{"val":"2"}},{"op":"add","path":"/inherits/e2","value":["B"]}]`,
							`[{"op":"remove","path":"/variables/B"},{"op":"remove","path":"/inherits/e2"}]`, "B"),
					},
				},
				{
					ID: "c2", CreatedAt: 20, CreatedByID: "u1",
					Actions: []ChangesetAction{
						versionAction(t,
							`[{"op":"replace","path":"/variables/B","value":{"val":"3"}}]`,
							`[{"op":"replace","path":"/variables/B","value":{"val":"2"}}]`, "B"),
					},
				},
				{
					ID: "c3", CreatedAt: 30, CreatedByID: "u1",
					Actions: []ChangesetAction{
						versionAction(t,
							`[{"op":"remove","path":"/variables/A"}]`,
							`[{"op":"add","path":"/variables/A","value":{"val":"1"}}]`, "A"),
						versionAction(t,
							`[{"op":"add","path":"/variables/C","value":{"val":"4"}}]`,
							`[{"op":"remove","path":"/variables/C"}]`, "C"),
					},
				},
			}},
		},
		Envs: map[string]EnvBlob{
			"e1||env":      {Key: "k", Env: json.RawMessage(`{"A":{"val":"1"},"B":{"val":"3"},"C":{"val":"4"}}`)},
			"e1||inherits": {Key: "k", Env: json.RawMessage(`{"inherits":{"e2":["A"]}}`)},
		},
	}
}

func versionParams() VersionParams {
	return VersionParams{EnvParentID: "a1", EnvironmentID: "e1"}
}

func TestVersionChangesetsFilterOrderAndCreatedAfter(t *testing.T) {
	st := versionsTestState(t)

	changesets := st.VersionChangesets(versionParams())
	if len(changesets) != 3 {
		t.Fatalf("changesets = %d, want 3", len(changesets))
	}
	if changesets[0].ID != "c1" || changesets[1].ID != "c2" || changesets[2].ID != "c3" {
		t.Fatalf("order = %v", []string{changesets[0].ID, changesets[1].ID, changesets[2].ID})
	}
	if len(changesets[0].Actions) != 2 {
		t.Fatalf("c1 actions = %d", len(changesets[0].Actions))
	}

	byKey := versionParams()
	byKey.EntryKeys = []string{"C"}
	changesets = st.VersionChangesets(byKey)
	if len(changesets) != 1 || changesets[0].ID != "c3" || len(changesets[0].Actions) != 1 {
		t.Fatalf("entry-key filter = %+v", changesets)
	}

	byA := versionParams()
	byA.EntryKeys = []string{"A"}
	changesets = st.VersionChangesets(byA)
	if len(changesets) != 2 || changesets[0].ID != "c1" || changesets[1].ID != "c3" {
		t.Fatalf("A filter = %+v", changesets)
	}

	after := int64(10)
	from := versionParams()
	from.CreatedAfter = &after
	changesets = st.VersionChangesets(from)
	if len(changesets) != 2 || changesets[0].ID != "c2" || changesets[1].ID != "c3" {
		t.Fatalf("createdAfter = %+v", changesets)
	}
	exact := int64(20)
	from.CreatedAfter = &exact
	if changesets := st.VersionChangesets(from); len(changesets) != 1 || changesets[0].ID != "c3" {
		t.Fatalf("createdAfter exact boundary = %+v", changesets)
	}

	other := versionParams()
	other.EnvParentID = "a2"
	if changesets := st.VersionChangesets(other); len(changesets) != 0 {
		t.Fatalf("other parent = %+v", changesets)
	}
}

func TestVersionChangesetsReverse(t *testing.T) {
	st := versionsTestState(t)
	params := versionParams()
	params.Reverse = true
	changesets := st.VersionChangesets(params)
	if len(changesets) != 3 || changesets[0].ID != "c3" || changesets[2].ID != "c1" {
		t.Fatalf("reverse order = %+v", changesets)
	}
	if got := changesets[0].Actions[0].Meta.EntryKeys[0]; got != "C" {
		t.Fatalf("reverse action order = %q, want C first", got)
	}
}

func TestActionsForVersion(t *testing.T) {
	st := versionsTestState(t)
	params := versionParams()

	params.Version = 2
	actions := st.ActionsForVersion(params)
	if len(actions) != 2 || actions[0].Meta.EntryKeys[0] != "A" || actions[1].Meta.EntryKeys[0] != "B" {
		t.Fatalf("v2 actions = %+v", actions)
	}

	params.Version = 4
	actions = st.ActionsForVersion(params)
	if len(actions) != 4 || actions[2].Meta.EntryKeys[0] != "B" {
		t.Fatalf("v4 actions = %+v", actions)
	}

	params.Version = -3
	if actions := st.ActionsForVersion(params); len(actions) != 3 {
		t.Fatalf("negative forward actions = %d", len(actions))
	}

	params.Version = 99
	if actions := st.ActionsForVersion(params); len(actions) != 5 {
		t.Fatalf("overshoot actions = %d", len(actions))
	}

	reverse := versionParams()
	reverse.Reverse = true
	reverse.Version = -1
	actions = st.ActionsForVersion(reverse)
	if len(actions) != 1 || actions[0].Meta.EntryKeys[0] != "C" {
		t.Fatalf("reverse -1 actions = %+v", actions)
	}
}

func TestEnvWithMetaForVersion(t *testing.T) {
	st := versionsTestState(t)

	cases := []struct {
		version int
		want    map[string]any
	}{
		{1, map[string]any{"A": map[string]any{"val": "1"}}},
		{2, map[string]any{"A": map[string]any{"val": "1"}, "B": map[string]any{"val": "2"}}},
		{3, map[string]any{"A": map[string]any{"val": "1"}, "B": map[string]any{"val": "3"}}},
		{4, map[string]any{"B": map[string]any{"val": "3"}}},
		{5, map[string]any{"B": map[string]any{"val": "3"}, "C": map[string]any{"val": "4"}}},
	}
	for _, tc := range cases {
		params := versionParams()
		params.Version = tc.version
		env, err := st.EnvWithMetaForVersion(params)
		if err != nil {
			t.Fatalf("v%d: %v", tc.version, err)
		}
		if got := DocVariables(env); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("v%d variables = %#v, want %#v", tc.version, got, tc.want)
		}
	}

	// v2 also replays the inherited entry set.
	params := versionParams()
	params.Version = 2
	env, err := st.EnvWithMetaForVersion(params)
	if err != nil {
		t.Fatal(err)
	}
	inherits := docInherits(env)
	if !reflect.DeepEqual(inherits["e2"], []string{"B"}) {
		t.Fatalf("v2 inherits = %#v", inherits)
	}
}

func TestEnvWithMetaForVersionReverse(t *testing.T) {
	st := versionsTestState(t)

	params := versionParams()
	params.Reverse = true
	params.Version = -1
	env, err := st.EnvWithMetaForVersion(params)
	if err != nil {
		t.Fatal(err)
	}
	// Base is the current committed env (A=1, B=3, C=4, inherits e2); the
	// newest committed action is "add C", so reverse removes C and keeps the
	// inherited entry.
	want := map[string]any{"A": map[string]any{"val": "1"}, "B": map[string]any{"val": "3"}}
	if got := DocVariables(env); !reflect.DeepEqual(got, want) {
		t.Fatalf("reverse -1 variables = %#v", got)
	}
	if inherits := docInherits(env); !reflect.DeepEqual(inherits["e2"], []string{"A"}) {
		t.Fatalf("reverse inherits = %#v", inherits)
	}

	params.Version = -2
	env, err = st.EnvWithMetaForVersion(params)
	if err != nil {
		t.Fatal(err)
	}
	// The next reverse action re-adds A; C stays removed.
	want = map[string]any{"A": map[string]any{"val": "1"}, "B": map[string]any{"val": "3"}}
	if got := DocVariables(env); !reflect.DeepEqual(got, want) {
		t.Fatalf("reverse -2 variables = %#v", got)
	}

	params.Version = 1
	if _, err := st.EnvWithMetaForVersion(params); err == nil {
		t.Fatal("reverse with a positive version must fail")
	}
}

func TestEnvWithMetaForVersionEntryKeyScoping(t *testing.T) {
	st := versionsTestState(t)
	st.PendingEnvUpdates = []json.RawMessage{
		json.RawMessage(`{"type":"envkey/client/UPDATE_ENTRY_VAL","payload":{"diffs":[{"op":"replace","path":"/variables/B","value":{"val":"99"}}]},"meta":{"envParentId":"a1","environmentId":"e1","entryKeys":["B"]}}`),
	}

	params := versionParams()
	params.Version = 2
	params.EntryKeys = []string{"B"}
	env, err := st.EnvWithMetaForVersion(params)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"A": map[string]any{"val": "1"}, // pending value wins
		"B": map[string]any{"val": "3"}, // replayed: the B entry-key filter selects both B actions (v1 add, v2 replace)
		"C": map[string]any{"val": "4"}, // pending only
	}
	if got := DocVariables(env); !reflect.DeepEqual(got, want) {
		t.Fatalf("scoped variables = %#v, want %#v", got, want)
	}
	// Pending keeps e2:["A"] (A is not selected); the replay contributes
	// e2:["B"], and the union preserves both.
	inherits := docInherits(env)
	if !reflect.DeepEqual(inherits["e2"], []string{"A", "B"}) {
		t.Fatalf("scoped inherits = %#v", inherits)
	}

	// Selecting A takes only e2 keys from the replay; the replay's A actions
	// (add then remove) contribute no inherits, and the pending e2:["A"] entry
	// is filtered out as scoped.
	params.EntryKeys = []string{"A"}
	env, err = st.EnvWithMetaForVersion(params)
	if err != nil {
		t.Fatal(err)
	}
	if got := docInherits(env); len(got) != 0 {
		t.Fatalf("A-scoped inherits = %#v", got)
	}
}

func TestVariableOrderForVersion(t *testing.T) {
	st := versionsTestState(t)
	st.PendingEnvUpdates = []json.RawMessage{
		json.RawMessage(`{"type":"envkey/client/UPDATE_ENTRY_VAL","payload":{"diffs":[{"op":"replace","path":"/variables/B","value":{"val":"99"}}]},"meta":{"envParentId":"a1","environmentId":"e1","entryKeys":["B"]}}`),
	}

	params := versionParams()
	params.Version = 2
	order, err := st.VariableOrderForVersion(params)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []string{"A", "B"}) {
		t.Fatalf("v2 order = %#v", order)
	}

	params.Version = 5
	order, err = st.VariableOrderForVersion(params)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []string{"B", "C"}) {
		t.Fatalf("v5 order = %#v", order)
	}

	// Pending keys come first, then the replayed scoped key (object spread).
	params.Version = 2
	params.EntryKeys = []string{"B"}
	order, err = st.VariableOrderForVersion(params)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []string{"A", "C", "B"}) {
		t.Fatalf("scoped order = %#v", order)
	}
}

func TestEnvWithMetaForVersionLocalOverrides(t *testing.T) {
	localsID := "a1|u1"
	st := &State{
		Changesets: map[string]ChangesetsBlob{
			localsID: {Key: "k", Changesets: []Changeset{
				{
					ID: "l1", CreatedAt: 1,
					Actions: []ChangesetAction{
						versionActionFor(t, "a1", localsID,
							`[{"op":"add","path":"/variables/L","value":{"val":"1"}}]`,
							`[{"op":"remove","path":"/variables/L"}]`, "L"),
						versionActionFor(t, "a1", localsID,
							`[{"op":"add","path":"/variables/M","value":{"val":"2"}}]`,
							`[{"op":"remove","path":"/variables/M"}]`, "M"),
					},
				},
			}},
		},
		Envs: map[string]EnvBlob{
			localsID + "||env": {Key: "k", Env: json.RawMessage(`{"L":{"val":"1"},"M":{"val":"2"}}`)},
		},
	}
	params := VersionParams{EnvParentID: "a1", EnvironmentID: localsID, Version: 1}
	env, err := st.EnvWithMetaForVersion(params)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"L": map[string]any{"val": "1"}}
	if got := DocVariables(env); !reflect.DeepEqual(got, want) {
		t.Fatalf("locals v1 = %#v", got)
	}

	// Reverse replay starts from the committed locals env.
	reverse := VersionParams{EnvParentID: "a1", EnvironmentID: localsID, Reverse: true, Version: -1}
	env, err = st.EnvWithMetaForVersion(reverse)
	if err != nil {
		t.Fatal(err)
	}
	want = map[string]any{"L": map[string]any{"val": "1"}}
	if got := DocVariables(env); !reflect.DeepEqual(got, want) {
		t.Fatalf("locals reverse -1 = %#v", got)
	}
}

func TestVersionNumberHelpers(t *testing.T) {
	st := versionsTestState(t)

	if got := st.LatestVersionNumber(versionParams()); got != 5 {
		t.Fatalf("latest = %d", got)
	}
	reverse := versionParams()
	reverse.Reverse = true
	if got := st.LatestVersionNumber(reverse); got != 0 {
		t.Fatalf("reverse latest = %d", got)
	}

	for version, want := range map[int]string{1: "c1", 3: "c2", 4: "c3", 5: "c3"} {
		params := versionParams()
		params.Version = version
		changeset := st.ChangesetForVersion(params)
		if changeset == nil || changeset.ID != want {
			t.Fatalf("changeset for v%d = %+v, want %s", version, changeset, want)
		}
	}
	missing := versionParams()
	missing.Version = 6
	if changeset := st.ChangesetForVersion(missing); changeset != nil {
		t.Fatalf("v6 changeset = %+v", changeset)
	}
	reverse.Version = -1
	if changeset := st.ChangesetForVersion(reverse); changeset == nil || changeset.ID != "c3" {
		t.Fatalf("reverse -1 changeset = %+v", changeset)
	}

	for number, want := range map[int]int{1: 3, 2: 4, 3: 6} {
		got, err := st.VersionForChangeset(versionParams(), number)
		if err != nil || got != want {
			t.Fatalf("version for changeset %d = %d (%v), want %d", number, got, err, want)
		}
	}
	if _, err := st.VersionForChangeset(versionParams(), 4); err == nil {
		t.Fatal("changeset 4 must fail")
	}

	changesets := st.VersionChangesets(versionParams())
	for _, tc := range []struct {
		changeset Changeset
		want      int
	}{{changesets[0], 1}, {changesets[1], 2}, {changesets[2], 3}} {
		got, err := st.ChangesetCommitNumber(versionParams(), tc.changeset)
		if err != nil || got != tc.want {
			t.Fatalf("commit number %s = %d (%v), want %d", tc.changeset.ID, got, err, tc.want)
		}
	}

	params := versionParams()
	params.Version = 2
	if got := st.EntryKeysForVersion(params); !reflect.DeepEqual(got, []string{"A", "B"}) {
		t.Fatalf("entry keys v2 = %#v", got)
	}
	params.Version = 5
	if got := st.EntryKeysForVersion(params); !reflect.DeepEqual(got, []string{"A", "B", "C"}) {
		t.Fatalf("entry keys v5 = %#v", got)
	}
}

func TestForceApplyEnvActionsCreatesMissingPaths(t *testing.T) {
	doc, err := EnvDoc(json.RawMessage(`{}`), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res := EnvWithMetaForActions([]ChangesetAction{
		versionAction(t,
			`[{"op":"replace","path":"/variables/MISSING","value":{"val":"x"}},{"op":"remove","path":"/variables/GONE"},{"op":"replace","path":"/inherits/new","value":["K"]}]`,
			`[]`, "MISSING"),
	}, doc, false)
	variables := DocVariables(res)
	if !reflect.DeepEqual(variables["MISSING"], map[string]any{"val": "x"}) {
		t.Fatalf("force replace = %#v", variables)
	}
	if _, ok := variables["GONE"]; ok {
		t.Fatalf("failed remove must be ignored: %#v", variables)
	}
	if inherits := docInherits(res); !reflect.DeepEqual(inherits["new"], []string{"K"}) {
		t.Fatalf("force inherits = %#v", inherits)
	}
}
