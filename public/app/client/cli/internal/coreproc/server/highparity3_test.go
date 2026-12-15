package server

import (
	"encoding/json"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// envs.go: fetched blobs for environments the current device can no longer
// read must be cleared, matching CLEAR_ORPHANED_BLOBS.
func TestClearOrphanedBlobPaths(t *testing.T) {
	f := loadedEnvFixture(t)
	grantWriteAccess(t, f)
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	asMap(graph[testEnvID])["envUpdatedAt"] = 100
	acct := f.store.accountState(testUserID)
	acct["envsFetchedAt"] = map[string]any{testAppID: 100}
	acct["changesetsFetchedAt"] = map[string]any{testAppID: 100}

	paths := f.store.clearOrphanedBlobPaths(testUserID, testUserID, testDeviceID)
	if len(paths) != 0 {
		t.Fatalf("authorized paths = %v, want none", paths)
	}

	delete(graph, "grant-1")
	paths = f.store.clearOrphanedBlobPaths(testUserID, testUserID, testDeviceID)
	foundEnv := false
	foundFetchedAt := false
	for _, path := range paths {
		if len(path) == 2 && path[0] == "envs" && path[1] == envComposite(testEnvID, "env") {
			foundEnv = true
		}
		if len(path) == 2 && path[0] == "envsFetchedAt" && path[1] == testAppID {
			foundFetchedAt = true
		}
	}
	if !foundEnv || !foundFetchedAt {
		t.Fatalf("orphan paths = %v, want env blob and fetchedAt", paths)
	}

	if _, ok := recordedActionSubset[actionClearOrphanedBlobs]; !ok {
		t.Fatal("CLEAR_ORPHANED_BLOBS must be registered")
	}
	f.store.clearOrphanedBlobs(testUserID)
	if f.store.envEntry(testUserID, envComposite(testEnvID, "env")) != nil {
		t.Fatal("orphaned env blob not removed")
	}
	if _, ok := asMap(f.store.accountState(testUserID)["envsFetchedAt"])[testAppID]; ok {
		t.Fatal("orphaned envsFetchedAt not removed")
	}
}

// trust.go: revoked/outdated trusted session pubkeys are cleared on graph
// updates, and queued root replacements are verified and committed.
func TestClearsRevokedSessionPubkeysOnGraphUpdate(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	otherPubkey, _, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	otherHash, err := pubkeyHash(otherPubkey)
	if err != nil {
		t.Fatal(err)
	}
	graph["device-2"] = map[string]any{
		"type": "orgUserDevice", "id": "device-2", "userId": testUserID,
		"approvedByType": "creator", "pubkey": rawPubkeyForTest(t, otherPubkey),
	}
	asMap(f.store.accountState(testUserID)["trustedSessionPubkeys"])[otherHash] =
		[]any{"root", rawPubkeyForTest(t, otherPubkey)}

	// A trusted local-key session is outside trustAttrsFor's subset and must be
	// kept: unsupported is not the same as revoked.
	localPubkey, _, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	localHash, err := pubkeyHash(localPubkey)
	if err != nil {
		t.Fatal(err)
	}
	graph["local-key-1"] = map[string]any{
		"type": "localKey", "id": "local-key-1", "pubkey": rawPubkeyForTest(t, localPubkey),
	}
	asMap(f.store.accountState(testUserID)["trustedSessionPubkeys"])[localHash] =
		[]any{"localKey", rawPubkeyForTest(t, localPubkey)}

	f.api.proxy = map[string]any{
		"graphUpdatedAt": json.Number("200"),
		"diffs":          []any{map[string]any{"op": "remove", "path": "/device-2"}},
	}
	if _, err := f.store.proxyGraphAction(testUserID, "envkey/api/RENAME_ORG",
		map[string]any{"name": "Renamed"}, nil, f.api,
		recordedActionSubset["envkey/api/RENAME_ORG"]); err != nil {
		t.Fatal(err)
	}
	sessions := asMap(f.store.accountState(testUserID)["trustedSessionPubkeys"])
	if _, ok := sessions[otherHash]; ok {
		t.Fatal("revoked session pubkey must be cleared after a graph update")
	}
	if _, ok := sessions[localHash]; !ok {
		t.Fatal("unsupported keyable types must not be treated as revoked")
	}
}

func TestProcessesRootPubkeyReplacement(t *testing.T) {
	f := newTestFixture(t)
	if _, err := f.store.refreshSession(testUserID, map[string]any{"omitGraphUpdatedAt": true}, nil, f.api); err != nil {
		t.Fatal(err)
	}
	newPubkey, newPrivkey, err := crypto.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	signedNew, err := crypto.SignPubkey(newPubkey, f.privkey)
	if err != nil {
		t.Fatal(err)
	}
	signedNewRaw := rawPubkeyForTest(t, signedNew)
	newHash, err := pubkeyHash(signedNew)
	if err != nil {
		t.Fatal(err)
	}
	rootHash, err := pubkeyHash(f.pubkey)
	if err != nil {
		t.Fatal(err)
	}
	chain := map[string]any{
		newHash: []any{"recoveryKey", signedNewRaw, rootHash},
	}
	signedChain, err := crypto.SignJsonTS(chain, newPrivkey)
	if err != nil {
		t.Fatal(err)
	}

	graph := f.store.accountState(testUserID)["graph"].(map[string]any)
	graph["replacement-1"] = map[string]any{
		"type": "rootPubkeyReplacement", "id": "replacement-1",
		"replacingPubkey":           signedNewRaw,
		"signedReplacingTrustChain": map[string]any{"data": signedChain.Data},
	}
	f.api.perAction = map[string]map[string]any{
		"envkey/api/UPDATE_TRUSTED_ROOT_PUBKEY": {"type": "success"},
	}
	if err := f.store.processRootPubkeyReplacements(testUserID, true, nil, f.api); err != nil {
		t.Fatal(err)
	}
	trusted := asMap(f.store.accountState(testUserID)["trustedRoot"])
	if len(asSlice(trusted[newHash])) == 0 {
		t.Fatalf("replacement root missing from trustedRoot: %v", trusted)
	}
	found := false
	for _, call := range f.api.calls {
		if call == "envkey/api/UPDATE_TRUSTED_ROOT_PUBKEY" {
			found = true
		}
	}
	if !found {
		t.Fatal("committed replacement must call UPDATE_TRUSTED_ROOT_PUBKEY")
	}
}
