package coreproc

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestApplyPatchEnvDoc(t *testing.T) {
	doc, err := EnvDoc(
		json.RawMessage(`{"A":{"val":"1"},"K/with~chars":{"val":"x"}}`),
		json.RawMessage(`{"env2":["A"]}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	patch := json.RawMessage(`[
		{"op":"add","path":"/variables/B","value":{"val":"2"}},
		{"op":"replace","path":"/variables/A","value":{"val":"1b"}},
		{"op":"remove","path":"/variables/K~1with~0chars"},
		{"op":"add","path":"/inherits/env3","value":["B"]},
		{"op":"add","path":"/inherits/env2/-","value":"C"},
		{"op":"remove","path":"/inherits/env2/0"}
	]`)
	gotAny, err := ApplyPatch(doc, patch)
	if err != nil {
		t.Fatal(err)
	}
	got := gotAny.(map[string]any)
	vars := DocVariables(got)
	if !reflect.DeepEqual(vars["B"], map[string]any{"val": "2"}) {
		t.Fatalf("B = %#v", vars["B"])
	}
	if !reflect.DeepEqual(vars["A"], map[string]any{"val": "1b"}) {
		t.Fatalf("A = %#v", vars["A"])
	}
	if _, ok := vars["K/with~chars"]; ok {
		t.Fatal("escaped key was not removed")
	}
	inherits := got["inherits"].(map[string]any)
	if !reflect.DeepEqual(inherits["env2"], []any{"C"}) {
		t.Fatalf("env2 = %#v", inherits["env2"])
	}
	if !reflect.DeepEqual(inherits["env3"], []any{"B"}) {
		t.Fatalf("env3 = %#v", inherits["env3"])
	}
}

func TestPendingUpdatesFilter(t *testing.T) {
	st := &State{PendingEnvUpdates: []json.RawMessage{
		json.RawMessage(`{"type":"envkey/client/CREATE_ENTRY","payload":{"diffs":[{"op":"add","path":"/variables/X","value":{"val":"1"}}]},"meta":{"envParentId":"p1","environmentId":"e1"}}`),
		json.RawMessage(`{"type":"envkey/client/CREATE_ENTRY","payload":{"diffs":[]},"meta":{"envParentId":"p1","environmentId":"e2"}}`),
	}}
	if got := st.PendingUpdates("p1", "e1"); len(got) != 1 || len(got[0].Diffs) == 0 {
		t.Fatalf("pending updates = %#v", got)
	}
	if got := st.PendingUpdates("p1", "e2"); len(got) != 1 {
		t.Fatalf("e2 pending = %#v", got)
	}
	if got := st.PendingUpdates("p2", "e1"); len(got) != 0 {
		t.Fatalf("unexpected pending = %#v", got)
	}
}
