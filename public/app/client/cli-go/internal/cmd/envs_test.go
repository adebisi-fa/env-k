package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc"
)

func envsGraph() coreproc.Graph {
	return coreproc.Graph{
		"a1": {Type: "app", ID: "a1", Name: "parity-app"},
		"e1": {
			Type: "environment", ID: "e1", EnvParentID: "a1", EnvironmentRoleID: "r1",
			Settings: json.RawMessage(`{"autoCommit":false}`),
		},
		"e2": {
			Type: "environment", ID: "e2", EnvParentID: "a1", EnvironmentRoleID: "r1",
			Settings: json.RawMessage(`{"autoCommit":false}`),
		},
		"b1": {
			Type: "environment", ID: "b1", EnvParentID: "a1", EnvironmentRoleID: "r1",
			IsSub: true, SubName: "parity-branch", ParentEnvironmentID: "e1",
		},
		"r1": {
			Type: "environmentRole", ID: "r1", Name: "Development",
			Settings: json.RawMessage(`{"autoCommit":false}`),
		},
	}
}

func TestEnvironmentTreeJSONCurrentBranch(t *testing.T) {
	got := environmentTreeJSON(envsGraph(), "a1", "", "b1")
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"id":"e1","name":"Development","branches":[{"id":"b1","name":"parity-branch"}],"currentBranch":{"id":"b1","name":"parity-branch"}},{"id":"e2","name":"Development","branches":[]}]`
	if string(raw) != want {
		t.Fatalf("tree json = %s", raw)
	}
}

func TestShowEnvsTableMultiEnvFixedWidths(t *testing.T) {
	st := &coreproc.State{
		Graph: envsGraph(),
		Envs: map[string]coreproc.EnvBlob{
			"e1||env": {Env: json.RawMessage(`{"A":{"val":"1"}}`)},
			"e2||env": {Env: json.RawMessage(`{"A":{"val":"2"}}`)},
		},
	}
	text, _ := showEnvsTable(st, &coreproc.Obj{ID: "a1", Name: "parity-app"}, []string{"e1", "e2"}, nil)
	top := strings.Split(text, "\n")[0]
	want := "┌" + strings.Repeat("─", 30) + "┬" + strings.Repeat("─", 34) + "┬" + strings.Repeat("─", 34) + "┐"
	if top != want {
		t.Fatalf("multi-env top = %q, want %q", top, want)
	}
	if !strings.Contains(text, "│ A ") {
		t.Fatalf("missing variable row:\n%s", text)
	}
}

func TestPendingDiffs(t *testing.T) {
	st := &coreproc.State{
		Graph: envsGraph(),
		Envs: map[string]coreproc.EnvBlob{
			"e1||env": {Env: json.RawMessage(`{"A":{"val":"1"}}`)},
		},
		PendingEnvUpdates: []json.RawMessage{
			json.RawMessage(`{"type":"envkey/client/CREATE_ENTRY","payload":{"diffs":[
				{"op":"add","path":"/variables/B","value":{"val":"2"}},
				{"op":"remove","path":"/variables/A"}
			]},"meta":{"envParentId":"a1","environmentId":"e1"}}`),
		},
	}
	pending, has := pendingDiffs(st, "a1", []string{"e1"}, nil)
	if !has {
		t.Fatal("expected pending diffs")
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]map[string]struct {
		FromValue *struct {
			Val string `json:"val"`
		} `json:"fromValue"`
		ToValue *struct {
			Val string `json:"val"`
		} `json:"toValue"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["e1"]["A"].FromValue == nil || decoded["e1"]["A"].FromValue.Val != "1" {
		t.Fatalf("A diff = %#v", decoded["e1"]["A"])
	}
	if decoded["e1"]["B"].ToValue == nil || decoded["e1"]["B"].ToValue.Val != "2" {
		t.Fatalf("B diff = %#v", decoded["e1"]["B"])
	}
}

func TestEnvsShowRejectsUnsupportedOverrides(t *testing.T) {
	cfg := tempConfig(t)
	srv := fakeCore(t, signedInState())
	stdout, stderr, code := runWithFakeCore(t, srv.URL, cfg,
		"envs", "show", "parity-app", "development", "--local-override", "--json")
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(stdout), &obj); err != nil {
		t.Fatal(err)
	}
	msg, _ := obj["error"].(string)
	if !strings.Contains(msg, "not supported in this build") {
		t.Fatalf("error = %q", msg)
	}
}
