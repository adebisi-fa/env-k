package server

// DECRYPT_ORG_ARCHIVE (port-cli-to-go §7.4): read a V1 org archive file,
// decrypt it with the export key (secretbox under sha256(encryptionKey)), and
// filter out objects already imported into the account. The companion
// EXPORT_ORG/IMPORT_ORG phase machine lives in orgexport.go/importorg.go.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

const actionDecryptOrgArchive = "envkey/client/DECRYPT_ORG_ARCHIVE"

// orgArchiveFilteredKeys are the archive arrays the TS filters; everything
// else is carried unfiltered (org_import_export.ts:187-193).
var orgArchiveFilteredKeys = []string{
	"apps", "blocks", "appBlocks", "nonDefaultEnvironmentRoles",
	"nonDefaultAppRoleEnvironmentRoles", "baseEnvironments", "subEnvironments",
	"localKeys", "servers", "orgUsers", "cliUsers", "appUserGrants",
}

func (s *stateStore) decryptOrgArchive(accountID string, payload map[string]any) (map[string]any, error) {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return nil, errors.New("account state missing")
	}
	for _, k := range []string{"unfilteredOrgArchive", "filteredOrgArchive", "decryptOrgArchiveError"} {
		delete(acct, k)
	}
	acct["isDecryptingOrgArchive"] = true

	fail := func(err error) (map[string]any, error) {
		errPayload := clientError(err)
		acct["decryptOrgArchiveError"] = errPayload
		if isV1, _ := payload["isV1Upgrade"].(bool); isV1 {
			s.proc["v1UpgradeError"] = errPayload
		}
		delete(acct, "isDecryptingOrgArchive")
		return nil, err
	}

	encryptionKey := asString(payload["encryptionKey"])
	if encryptionKey == "" {
		return fail(errors.New("missing encryption key"))
	}
	filePath := asString(payload["filePath"])
	if fileName := asString(payload["fileName"]); fileName != "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fail(err)
		}
		filePath = filepath.Join(home, ".envkey", "archives", fileName)
	}
	if filePath == "" {
		return fail(errors.New("missing archive file path"))
	}

	raw, err := os.ReadFile(filePath)
	if err != nil {
		return fail(err)
	}
	var encrypted crypto.EncryptedData
	if err := json.Unmarshal(raw, &encrypted); err != nil {
		return fail(errors.New("Error parsing encrypted archive"))
	}
	// crypto.DecryptSymmetric(sha256s the key internally, matching TS
	// encryptSymmetricWithKey(data, encryptionKey).
	archiveJSON, err := crypto.DecryptSymmetric(&encrypted, []byte(encryptionKey))
	if err != nil {
		return fail(errors.New("Invalid encryption key"))
	}
	var archive map[string]any
	if err := json.Unmarshal(archiveJSON, &archive); err != nil {
		return fail(errors.New("Error parsing decrypted archive"))
	}

	filtered := s.filterOrgArchive(accountID, archive)
	acct["unfilteredOrgArchive"] = archive
	acct["filteredOrgArchive"] = filtered
	delete(acct, "isDecryptingOrgArchive")
	return map[string]any{"unfiltered": archive, "filtered": filtered}, nil
}

// filterOrgArchive mirrors org_import_export.ts:175-262.
func (s *stateStore) filterOrgArchive(accountID string, archive map[string]any) map[string]any {
	alreadyImported := map[string]bool{}
	for _, raw := range s.graph(accountID) {
		if obj := asMap(raw); obj != nil {
			if id := asString(obj["importId"]); id != "" {
				alreadyImported[id] = true
			}
		}
	}
	existingEmails := map[string]bool{}
	for _, raw := range s.graph(accountID) {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == "orgUser" {
			existingEmails[asString(obj["email"])] = true
		}
	}

	filtered := map[string]any{}
	for key, value := range archive {
		if !containsStringValue(orgArchiveFilteredKeys, key) {
			filtered[key] = value
		}
	}

	filterByID := func(key string) []any {
		items := asSlice(archive[key])
		out := make([]any, 0, len(items))
		for _, raw := range items {
			obj := asMap(raw)
			if obj == nil || alreadyImported[asString(obj["id"])] {
				continue
			}
			out = append(out, raw)
		}
		return out
	}
	filterByComposite := func(key string, fields ...string) []any {
		items := asSlice(archive[key])
		out := make([]any, 0, len(items))
		for _, raw := range items {
			obj := asMap(raw)
			if obj == nil {
				continue
			}
			parts := make([]string, 0, len(fields))
			for _, field := range fields {
				parts = append(parts, asString(obj[field]))
			}
			if alreadyImported[joinComposite(parts)] {
				continue
			}
			out = append(out, raw)
		}
		return out
	}
	sortByName := func(items []any) []any {
		sorted := append([]any{}, items...)
		sort.SliceStable(sorted, func(i, j int) bool {
			return asString(asMap(sorted[i])["name"]) < asString(asMap(sorted[j])["name"])
		})
		return sorted
	}

	filtered["apps"] = sortByName(filterByID("apps"))
	filtered["blocks"] = sortByName(filterByID("blocks"))
	filtered["appBlocks"] = filterByComposite("appBlocks", "appId", "blockId")
	filtered["nonDefaultEnvironmentRoles"] = filterByID("nonDefaultEnvironmentRoles")
	filtered["nonDefaultAppRoleEnvironmentRoles"] = filterByComposite("nonDefaultAppRoleEnvironmentRoles", "environmentRoleId")

	filtered["baseEnvironments"] = filterByID("baseEnvironments")
	filtered["subEnvironments"] = filterByID("subEnvironments")
	filtered["localKeys"] = filterByComposite("localKeys", "environmentId", "userId", "name")
	filtered["servers"] = filterByComposite("servers", "environmentId", "name")

	orgUsers := asSlice(archive["orgUsers"])
	keptUsers := make([]any, 0, len(orgUsers))
	for _, raw := range orgUsers {
		obj := asMap(raw)
		if obj == nil || alreadyImported[asString(obj["id"])] || existingEmails[asString(obj["email"])] {
			continue
		}
		keptUsers = append(keptUsers, raw)
	}
	sort.SliceStable(keptUsers, func(i, j int) bool {
		left := asMap(keptUsers[i])
		right := asMap(keptUsers[j])
		return asString(left["lastName"])+" "+asString(left["firstName"]) <
			asString(right["lastName"])+" "+asString(right["firstName"])
	})
	filtered["orgUsers"] = keptUsers

	filtered["cliUsers"] = sortByName(filterByID("cliUsers"))
	filtered["appUserGrants"] = filterByComposite("appUserGrants", "appId", "userId")
	return filtered
}

func containsStringValue(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func joinComposite(parts []string) string {
	out := ""
	for i, part := range parts {
		if i > 0 {
			out += "|"
		}
		out += part
	}
	return out
}
