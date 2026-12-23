package cmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestStrictLeafPositionalArgs(t *testing.T) {
	cases := [][]string{
		{"core", "stop", "extra"},
		{"core", "status", "extra"},
		{"core", "token", "extra"},
		{"core", "rotate-token", "extra"},
		{"logs", "extra"},
		{"rbac", "org-roles", "extra"},
		{"rbac", "app-roles", "extra"},
		{"rbac", "environment-roles", "extra"},
	}
	for _, args := range cases {
		var out, errOut bytes.Buffer
		if code := Run(Options{Out: &out, Err: &errOut}, args); code == 0 {
			t.Fatalf("%v accepted extra positional arguments", args)
		}
		// The failure must be Cobra's strict positional rejection, not an
		// unrelated auth/core error later in the command.
		if !strings.Contains(errOut.String(), `unknown command "extra"`) {
			t.Fatalf("%v rejected for the wrong reason: %q", args, errOut.String())
		}
	}
}

func TestRootAndGroupsDemandSubcommand(t *testing.T) {
	for _, group := range []string{"", "archives", "hosts", "org", "rbac"} {
		args := []string{}
		if group != "" {
			args = append(args, group)
		}
		var out, errOut bytes.Buffer
		if code := Run(Options{Out: &out, Err: &errOut}, args); code == 0 {
			t.Fatalf("%q exited 0 without a command", strings.Join(args, " "))
		}
		if out.Len() == 0 {
			t.Fatalf("%q did not print help", strings.Join(args, " "))
		}
	}
}

func TestGroupDemandSubcommandAutoMode(t *testing.T) {
	for _, group := range []string{"archives", "hosts", "org", "rbac"} {
		var out, errOut bytes.Buffer
		code := Run(Options{Out: &out, Err: &errOut}, []string{group, "--json"})
		if code != 1 {
			t.Fatalf("%s --json exit = %d (stdout %q stderr %q)", group, code, out.String(), errOut.String())
		}
		var obj struct {
			OK      bool   `json:"ok"`
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		if err := json.Unmarshal(out.Bytes(), &obj); err != nil {
			t.Fatalf("%s --json is not JSON: %v (%q)", group, err, out.String())
		}
		if obj.OK || obj.Message == "" || obj.Error != "" {
			t.Fatalf("%s --json = %#v, want message and no error", group, obj)
		}
	}
}

func subcommand(root *cobra.Command, path ...string) *cobra.Command {
	cur := root
	for _, name := range path {
		var next *cobra.Command
		for _, c := range cur.Commands() {
			if c.Name() == name {
				next = c
				break
			}
		}
		if next == nil {
			return nil
		}
		cur = next
	}
	return cur
}

func TestEnvsShowKeysAlias(t *testing.T) {
	a := newApp(Options{})
	show := subcommand(a.root, "envs", "show")
	if show == nil {
		t.Fatal("envs show not registered")
	}
	if show.Flags().Lookup("keys") == nil {
		t.Fatal("envs show is missing the --keys alias for --vars")
	}
	aliasShow := subcommand(a.root, "show")
	if aliasShow == nil || aliasShow.Flags().Lookup("keys") == nil {
		t.Fatal("top-level show is missing the --keys alias for --vars")
	}
}

func TestCLIKeysListExcludesDeletedAndDeactivated(t *testing.T) {
	state := signedInState()
	graph := state["graph"].(map[string]any)
	graph["cu1"] = map[string]any{"type": "cliUser", "id": "cu1", "name": "active", "orgRoleId": "r1"}
	graph["cu2"] = map[string]any{"type": "cliUser", "id": "cu2", "name": "off", "orgRoleId": "r1", "deactivatedAt": 1}
	graph["cu3"] = map[string]any{"type": "cliUser", "id": "cu3", "name": "gone", "orgRoleId": "r1", "deletedAt": 1}

	srv := fakeCore(t, state)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "cli-keys", "list", "--json")
	if code != 0 {
		t.Fatalf("exit = %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	var out struct {
		CLIKeys []struct {
			ID string `json:"id"`
		} `json:"cliKeys"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.CLIKeys) != 1 || out.CLIKeys[0].ID != "cu1" {
		t.Fatalf("cliKeys = %#v, want only cu1", out.CLIKeys)
	}
}

func multiAccountState() map[string]any {
	state := signedInState()
	accounts := state["orgUserAccounts"].(map[string]any)
	accounts["u2"] = map[string]any{
		"type": "clientUserAuth", "token": "session", "userId": "u2",
		"orgId": "o1", "orgName": "Second Org", "email": "b@b.c",
		"deviceName": "parity-device", "hostUrl": "localhost",
		"privkey": map[string]any{"keys": map[string]any{}},
	}
	state["defaultAccountId"] = "u2"
	return state
}

func TestForcedAccountSelectionForInitAndResync(t *testing.T) {
	state := multiAccountState()
	srv := fakeCore(t, state)
	for _, args := range [][]string{
		{"init", "parity-app", "--json"},
		{"hosts", "resync-failover", "--json"},
	} {
		stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), args...)
		if code != 1 {
			t.Fatalf("%v exit = %d, want 1 (stdout %q stderr %q)", args, code, stdout, stderr)
		}
		if !strings.Contains(stdout, "Multiple accounts found") {
			t.Fatalf("%v stdout = %q, want multiple-account error", args, stdout)
		}
	}
}

func TestForcedAccountSelectionHonorsExplicitAccount(t *testing.T) {
	state := stateWith(
		auth("u1", "a@example.com", "Org One", "token"),
		auth("u2", "b@example.com", "Org Two", "token"),
	)
	state.DefaultAccountID = "u1"
	got, err := selectAccountForced(state, "B@example.com", "")
	if err != nil || got.UserID != "u2" {
		t.Fatalf("forced explicit account = %+v, %v", got, err)
	}
	if _, err := selectAccountForced(state, "", ""); err == nil {
		t.Fatal("forced selection with multiple accounts and no --account must fail")
	}
}

func TestGlobalVerboseFlagAccepted(t *testing.T) {
	a := newApp(Options{})
	if a.root.PersistentFlags().Lookup("verbose") == nil {
		t.Fatal("global --verbose flag is missing")
	}
	var out, errOut bytes.Buffer
	if code := Run(Options{Out: &out, Err: &errOut}, []string{"--verbose", "--version"}); code != 0 {
		t.Fatalf("--verbose --version exit = %d (stderr %q)", code, errOut.String())
	}
}

func TestAccountsListRendersPendingSelfHosted(t *testing.T) {
	state := signedInState()
	state["pendingSelfHostedDeployments"] = []any{map[string]any{
		"type": "pendingSelfHostedDeployment", "orgName": "Pending Org",
		"email": "pending@example.com", "hostUrl": "pending.local",
		"deviceName": "pending-device", "requiresPassphrase": false,
		"requiresLockout": false, "lockoutMs": 0,
	}}
	srv := fakeCore(t, state)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), "accounts", "list")
	if code != 0 {
		t.Fatalf("exit = %d (stdout %q stderr %q)", code, stdout, stderr)
	}
	for _, want := range []string{"You have 2 EnvKey accounts", "Pending Org", "Pending"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("accounts output missing %q:\n%s", want, stdout)
		}
	}
}
