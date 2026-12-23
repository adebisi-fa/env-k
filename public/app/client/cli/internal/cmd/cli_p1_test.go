package cmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

// yargs failFn emits a JSON error even when flag parsing fails.
func TestJSONModeParserErrorsAreJSON(t *testing.T) {
	cases := [][]string{
		{"--json", "logs", "--not-a-flag"},
		{"--json", "not-a-command"},
		{"--json", "core", "stop", "extra"},
	}
	for _, args := range cases {
		var out, errBuf bytes.Buffer
		if code := Run(Options{Out: &out, Err: &errBuf}, args); code != 1 {
			t.Fatalf("%v exit = %d, want 1", args, code)
		}
		var parsed map[string]any
		if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
			t.Fatalf("%v stdout = %q, want JSON: %v", args, out.String(), err)
		}
		if parsed["ok"] != false || parsed["message"] == nil || parsed["error"] != nil {
			t.Fatalf("%v parsed = %v, want ok:false + message and no error", args, parsed)
		}
	}
}

// --message implies --commit, like yargs implies.
func TestEnvsSetMessageImpliesCommit(t *testing.T) {
	state := writeState()
	srv, actions := writeFakeCore(t, state, nil, func(actionType string) string {
		if actionType == "envkey/client/COMMIT_ENVS" {
			return "commit failed"
		}
		return ""
	})
	_, _, _ = runWithFakeCore(t, srv.URL, tempConfig(t), "envs", "set",
		"parity-app", "development", "A=1", "--message", "msg", "--json")
	var sawSet, sawCommit bool
	for _, action := range *actions {
		switch action.Type {
		case "envkey/client/UPDATE_ENTRY_VAL":
			sawSet = true
		case "envkey/client/COMMIT_ENVS":
			sawCommit = true
		}
	}
	if !sawSet || !sawCommit {
		t.Fatalf("actions = %+v, want UPDATE_ENTRY_VAL + COMMIT_ENVS", *actions)
	}
}

func writeProjectFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestVerboseLogsProjectDetection(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, ".envkey", `{"orgId":"o1","appId":"a1"}`)
	cfg := tempConfig(t)
	appxChdir(t, dir)
	srv := fakeCore(t, signedInState())

	_, stderr, code := runWithFakeCore(t, srv.URL, cfg, "apps", "current", "--verbose")
	if code != 0 {
		t.Fatalf("verbose exit = %d (stderr %q)", code, stderr)
	}
	if !strings.Contains(stderr, "detect app:") {
		t.Fatalf("verbose stderr = %q, want detection diagnostics", stderr)
	}

	_, quiet, code := runWithFakeCore(t, srv.URL, cfg, "apps", "current")
	if code != 0 {
		t.Fatalf("quiet exit = %d", code)
	}
	if quiet != "" {
		t.Fatalf("non-verbose stderr = %q, want empty", quiet)
	}
}

func TestDetectProjectFromEnvkey(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ENVKEY", "idpart-encryption-key")
	got := detectProject(projectState(), dir)
	if got == nil || got.AppID != "a1" || got.EnvironmentID != "e1" || got.AccountID != "u1" {
		t.Fatalf("detected = %+v", got)
	}
}

func TestDetectProjectFromDotenvkey(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, ".envkey", `{"orgId":"o1","appId":"a1"}`)
	got := detectProject(projectState(), dir)
	if got == nil || got.AppID != "a1" || got.AccountID != "u1" {
		t.Fatalf("detected = %+v", got)
	}
}

func TestDetectProjectFromDotenv(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, ".env", "ENVKEY=idpart-encryption-key\n")
	got := detectProject(projectState(), dir)
	if got == nil || got.AppID != "a1" || got.EnvironmentID != "e1" {
		t.Fatalf("detected = %+v", got)
	}
}

// envs show with no app argument uses the detected project.
func TestEnvsShowUsesDetectedProject(t *testing.T) {
	t.Setenv("ENVKEY", "idpart-encryption-key")
	state := map[string]any{
		"locked": false, "defaultAccountId": "u1",
		"orgUserAccounts": map[string]any{
			"u1": map[string]any{"type": "clientUserAuth", "token": "t", "userId": "u1", "orgId": "o1", "email": "a@b.c", "privkey": map[string]any{"keys": map[string]any{}}},
		},
		"graph": map[string]any{
			"o1":  map[string]any{"type": "org", "id": "o1", "name": "Org", "settings": map[string]any{}},
			"a1":  map[string]any{"type": "app", "id": "a1", "name": "App"},
			"e1":  map[string]any{"type": "environment", "id": "e1", "envParentId": "a1", "environmentRoleId": "er1", "envUpdatedAt": 1},
			"er1": map[string]any{"type": "environmentRole", "id": "er1", "defaultName": "Development", "isDefault": true},
			"g1": map[string]any{
				"type": "generatedEnvkey", "id": "g1", "appId": "a1", "environmentId": "e1",
				"envkeyIdPartHash": projectState().Graph["g1"].EnvkeyIDPartHash,
			},
		},
		"envs": map[string]any{},
	}
	srv, _ := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "envs", "show", "--json")
	if code != 0 {
		t.Fatalf("exit = %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	if strings.Contains(stderr, "Missing required") {
		t.Fatalf("detection did not supply the app/environment: %q", stderr)
	}
}

func projectState() *coreproc.State {
	hash := sha256.Sum256([]byte("idpart"))
	graph := coreproc.Graph{
		"o1": {Type: "org", ID: "o1", Name: "Org"},
		"a1": {Type: "app", ID: "a1", Name: "App"},
		"e1": {Type: "environment", ID: "e1", EnvParentID: "a1"},
		"g1": {
			Type: "generatedEnvkey", ID: "g1", AppID: "a1", EnvironmentID: "e1",
			EnvkeyIDPartHash: hex.EncodeToString(hash[:]),
		},
	}
	return &coreproc.State{
		DefaultAccountID: "u1",
		OrgUserAccounts: map[string]coreproc.Auth{
			"u1": {Type: "clientUserAuth", Token: "t", UserID: "u1", OrgID: "o1", Email: "a@b.c"},
		},
		Graph: graph,
	}
}
