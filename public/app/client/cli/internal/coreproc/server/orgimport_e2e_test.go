//go:build e2e

package server

// IMPORT_ORG e2e replay (task 7.3d): restores the parity harness's
// source_state.sql (source org + archive file present, no target org),
// registers the target org against the local community API, runs the Go
// import, and writes a semantic snapshot for comparison with the TS oracle's
// target_snapshot.json.
//
// Run via scripts/parity/org_import_go.sh (sets ORGK_E2E=1).

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func e2eRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		if _, err := os.Stat(filepath.Join(dir, "scripts", "parity", "org_import.ts")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("repo root not found")
	return ""
}

func communityAuth(t *testing.T, root string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "public", "app", "api", "runtimes", "express", ".community.env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "COMMUNITY_AUTH_DEV_ONLY=") {
			return strings.TrimSpace(strings.TrimPrefix(line, "COMMUNITY_AUTH_DEV_ONLY="))
		}
	}
	t.Fatal("COMMUNITY_AUTH_DEV_ONLY not found")
	return ""
}

func runBash(t *testing.T, script string) string {
	t.Helper()
	out, err := exec.Command("bash", "-lc", script).CombinedOutput()
	if err != nil {
		t.Fatalf("command failed: %v\n%s", err, out)
	}
	return string(out)
}

func verificationToken(t *testing.T, email string) string {
	t.Helper()
	out := runBash(t, `docker exec envkey_community_mysql8 mysql -N envkey_development_community -e "select body from objects where pkey='`+email+`|verifications' order by createdAt desc limit 1"`)
	var body map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &body); err != nil {
		t.Fatalf("parse verification: %v (%s)", err, out)
	}
	token := asString(body["token"])
	if token == "" {
		t.Fatal("no verification token")
	}
	return token
}

func envLabelFor(graph map[string]any, env map[string]any) string {
	if env == nil {
		return ""
	}
	role := asMap(graph[asString(env["environmentRoleId"])])
	roleName := asString(role["name"])
	if truthy(role["isDefault"]) {
		roleName = asString(role["defaultName"])
	}
	if truthy(env["isSub"]) {
		return roleName + "/" + asString(env["subName"])
	}
	return roleName
}

func roleNameFor(graph map[string]any, roleID string) string {
	role := asMap(graph[roleID])
	if role == nil {
		return ""
	}
	if truthy(role["isDefault"]) {
		return asString(role["defaultName"])
	}
	return asString(role["name"])
}

// semanticOrgSnapshot mirrors the TS oracle snapshot: ids are replaced by
// names/labels so the two runs are directly comparable.
func semanticOrgSnapshot(s *stateStore, accountID string) map[string]any {
	graph := s.graph(accountID)
	byType := map[string][]map[string]any{}
	for _, raw := range graph {
		obj := asMap(raw)
		if obj == nil {
			continue
		}
		byType[asString(obj["type"])] = append(byType[asString(obj["type"])], obj)
	}
	envs := asMap(s.accountState(accountID)["envs"])
	envVariables := func(env map[string]any) map[string]any {
		composite := configComposite(asString(env["id"]), "env", "")
		variables := asMap(asMap(envs[composite])["env"])
		out := map[string]any{}
		for key, rawCell := range variables {
			cell := asMap(rawCell)
			if cell == nil {
				continue
			}
			if val, ok := cell["val"]; ok && val != nil {
				out[key] = asString(val)
			} else if inheritsID := asString(cell["inheritsEnvironmentId"]); inheritsID != "" {
				out[key] = "inherits:" + envLabelFor(graph, asMap(graph[inheritsID]))
			}
		}
		return out
	}
	envsFor := func(parentID string) []any {
		var out []any
		for _, env := range byType["environment"] {
			if asString(env["envParentId"]) != parentID {
				continue
			}
			out = append(out, map[string]any{"label": envLabelFor(graph, env), "variables": envVariables(env)})
		}
		sort.SliceStable(out, func(i, j int) bool {
			return asString(asMap(out[i])["label"]) < asString(asMap(out[j])["label"])
		})
		return out
	}
	nullImportID := func(obj map[string]any) any {
		if id := asString(obj["importId"]); id != "" {
			return id
		}
		return nil
	}

	org := map[string]any{}
	if len(byType["org"]) > 0 {
		org = byType["org"][0]
	}
	apps := make([]any, 0)
	for _, app := range byType["app"] {
		var blocks []string
		for _, ab := range byType["appBlock"] {
			if asString(ab["appId"]) == asString(app["id"]) {
				if block := asMap(graph[asString(ab["blockId"])]); block != nil {
					blocks = append(blocks, asString(block["name"]))
				}
			}
		}
		sort.Strings(blocks)
		blocksAny := make([]any, len(blocks))
		for i, b := range blocks {
			blocksAny[i] = b
		}
		apps = append(apps, map[string]any{
			"name": app["name"], "importId": nullImportID(app),
			"blocks": blocksAny, "envs": envsFor(asString(app["id"])),
		})
	}
	sort.SliceStable(apps, func(i, j int) bool {
		return asString(asMap(apps[i])["name"]) < asString(asMap(apps[j])["name"])
	})
	blocks := make([]any, 0)
	for _, block := range byType["block"] {
		blocks = append(blocks, map[string]any{
			"name": block["name"], "importId": nullImportID(block),
			"envs": envsFor(asString(block["id"])),
		})
	}
	sort.SliceStable(blocks, func(i, j int) bool {
		return asString(asMap(blocks[i])["name"]) < asString(asMap(blocks[j])["name"])
	})
	servers := make([]any, 0)
	for _, server := range byType["server"] {
		app := asMap(graph[asString(server["appId"])])
		servers = append(servers, map[string]any{
			"app":  asString(app["name"]),
			"env":  envLabelFor(graph, asMap(graph[asString(server["environmentId"])])),
			"name": server["name"],
		})
	}
	sort.SliceStable(servers, func(i, j int) bool {
		a, b := asMap(servers[i]), asMap(servers[j])
		return asString(a["app"])+"|"+asString(a["env"])+"|"+asString(a["name"]) <
			asString(b["app"])+"|"+asString(b["env"])+"|"+asString(b["name"])
	})
	cliUsers := make([]any, 0)
	for _, cli := range byType["cliUser"] {
		cliUsers = append(cliUsers, map[string]any{"name": cli["name"], "orgRole": roleNameFor(graph, asString(cli["orgRoleId"]))})
	}
	sort.SliceStable(cliUsers, func(i, j int) bool {
		return asString(asMap(cliUsers[i])["name"]) < asString(asMap(cliUsers[j])["name"])
	})
	orgUsers := make([]any, 0)
	for _, user := range byType["orgUser"] {
		orgUsers = append(orgUsers, map[string]any{
			"email": user["email"], "firstName": user["firstName"],
			"lastName": user["lastName"], "orgRole": roleNameFor(graph, asString(user["orgRoleId"])),
		})
	}
	sort.SliceStable(orgUsers, func(i, j int) bool {
		return asString(asMap(orgUsers[i])["email"]) < asString(asMap(orgUsers[j])["email"])
	})
	grants := make([]any, 0)
	for _, grant := range byType["appUserGrant"] {
		app := asMap(graph[asString(grant["appId"])])
		user := asMap(graph[asString(grant["userId"])])
		grants = append(grants, map[string]any{
			"app": asString(app["name"]), "user": asString(user["email"]),
			"appRole": roleNameFor(graph, asString(grant["appRoleId"])),
		})
	}
	sort.SliceStable(grants, func(i, j int) bool {
		a, b := asMap(grants[i]), asMap(grants[j])
		return asString(a["app"])+"|"+asString(a["user"]) < asString(b["app"])+"|"+asString(b["user"])
	})

	return map[string]any{
		"orgName": asString(org["name"]),
		"apps":    apps, "blocks": blocks, "servers": servers,
		"cliUsers": cliUsers, "orgUsers": orgUsers, "appUserGrants": grants,
	}
}

func TestImportOrgE2E(t *testing.T) {
	if os.Getenv("ORGK_E2E") == "" {
		t.Skip("set ORGK_E2E=1 (scripts/parity/org_import_go.sh)")
	}
	root := e2eRepoRoot(t)
	stateDir := filepath.Join(root, "scripts", "parity", ".state", "org_import")
	keyRaw, err := os.ReadFile(filepath.Join(stateDir, "key.txt"))
	if err != nil {
		t.Fatal(err)
	}
	encryptionKey := strings.TrimSpace(string(keyRaw))
	community := communityAuth(t, root)

	// Restore the DB with only the source org + archive present.
	runBash(t, `docker exec -i envkey_community_mysql8 mysql envkey_development_community < "`+filepath.Join(stateDir, "source_state.sql")+`"`)

	defaultAPIHost = "localdev-community.envkey.com:2999"
	api := newAPIClient()
	client := map[string]any{"clientName": "app", "clientVersion": "2.6.0"}
	store, err := newStateStore(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}

	const targetEmail = "org-import-tgt@parity.local"
	if _, err := api.postUnauthAction(store, "envkey/api/CREATE_EMAIL_VERIFICATION",
		map[string]any{"authType": "sign_up", "email": targetEmail, "communityAuth": community},
		client, []string{"hostAction"}); err != nil {
		t.Fatal(err)
	}
	token := verificationToken(t, targetEmail)
	res, err := store.register("e2e", map[string]any{
		"test": true,
		"user": map[string]any{"firstName": "Import", "lastName": "Owner", "email": targetEmail},
		"org": map[string]any{"name": "Import Target Org", "settings": map[string]any{
			"auth": map[string]any{
				"inviteExpirationMs": 86400000, "deviceGrantExpirationMs": 86400000,
				"tokenExpirationMs": 2419200000,
			},
			"crypto": map[string]any{"requiresPassphrase": false, "requiresLockout": false},
			"envs":   map[string]any{"autoCaps": true, "autoCommitLocals": false},
		}},
		"device":   map[string]any{"name": "tgt-device"},
		"provider": "email", "emailVerificationToken": token,
		"hostType": "community", "communityAuth": community,
	}, client, api)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	userID := asString(asMap(res)["userId"])
	if userID == "" {
		t.Fatal("register missing userId")
	}

	if _, err := store.decryptOrgArchive(userID, map[string]any{
		"filePath": filepath.Join(stateDir, "archive.json"), "encryptionKey": encryptionKey,
	}); err != nil {
		t.Fatalf("decrypt archive: %v", err)
	}
	if _, err := store.importOrg(userID, "e2e", map[string]any{
		"importOrgUsers": true, "importCliUsers": true, "importServers": true,
		"importLocalKeys": false, "regenServerKeys": true,
	}, client, api); err != nil {
		acct := store.accountState(userID)
		t.Fatalf("import: %v (status=%v error=%v)", err, acct["importOrgStatus"], acct["importOrgError"])
	}

	// Export the imported org with the Go writer; the shell runner decrypts it
	// with the TS crypto to prove the archive format/ciphertext is TS-readable.
	exportRes, err := store.exportOrg(userID, "e2e", map[string]any{
		"filePath": filepath.Join(stateDir, "go_export.json"),
	}, client, api)
	if err != nil {
		t.Fatalf("export go archive: %v", err)
	}
	exportKey := asString(asMap(exportRes)["encryptionKey"])
	if exportKey == "" {
		t.Fatal("export missing encryptionKey")
	}
	if err := os.WriteFile(filepath.Join(stateDir, "go_export_key.txt"), []byte(exportKey+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	snapshot := semanticOrgSnapshot(store, userID)
	raw, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "go_snapshot.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s", filepath.Join(stateDir, "go_snapshot.json"))
}
