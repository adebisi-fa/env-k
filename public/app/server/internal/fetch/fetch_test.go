package fetch

import (
	"testing"

	"github.com/envkey/envkey/public/app/server/internal/db"
)

func TestResponseIncludesPendingRootPubkeyReplacements(t *testing.T) {
	envkey := &db.Object{Pkey: "org", Body: map[string]any{"id": "ge1"}}
	replacements := []db.Object{
		{Body: map[string]any{"id": "r1", "replacingPubkeyId": "pk1",
			"processedAtById": map[string]any{"ge1": false}}},
		{Body: map[string]any{"id": "r2",
			"processedAtById": map[string]any{"ge1": 100}}},
	}
	resp := Response(envkey, nil, nil, replacements)
	list, _ := resp["rootPubkeyReplacements"].([]map[string]any)
	if len(list) != 1 || list[0]["id"] != "r1" {
		t.Fatalf("replacements = %#v", resp["rootPubkeyReplacements"])
	}
}

// A stored inheritanceOverride key and blob must ride the fetch response under
// inheritanceOverrides[baseEnvId]; envk-source resolves inherited variables from
// that part only.
func TestResponseIncludesInheritanceOverrides(t *testing.T) {
	envkey := &db.Object{Pkey: "org", Body: map[string]any{"id": "ge1"}}
	env := db.Object{
		Body: map[string]any{"environmentId": "dev-1", "envType": "env"},
		Data: []byte(`{"data":"env-data","nonce":"n1"}`),
	}
	override := db.Object{
		Body: map[string]any{
			"environmentId":         "dev-1",
			"envType":               "inheritanceOverrides",
			"inheritsEnvironmentId": "prod-1",
		},
		Data: []byte(`{"data":"override-key","nonce":"n2"}`),
	}
	blob := db.Object{
		Body: map[string]any{
			"environmentId":         "dev-1",
			"envType":               "inheritanceOverrides",
			"inheritsEnvironmentId": "prod-1",
		},
		Data: []byte(`{"data":"override-blob","nonce":"n3"}`),
	}
	blobs := map[string]*db.Object{Composite(&blob): &blob}

	resp := Response(envkey, []db.Object{env, override}, blobs, nil)
	overrides, _ := resp["inheritanceOverrides"].(map[string]any)
	entry, _ := overrides["prod-1"].(map[string]any)
	if entry == nil {
		t.Fatalf("inheritanceOverrides = %#v", resp["inheritanceOverrides"])
	}
	if entry["encryptedEnv"] == nil || entry["encryptedKey"] == nil {
		t.Fatalf("override entry = %#v", entry)
	}
}
