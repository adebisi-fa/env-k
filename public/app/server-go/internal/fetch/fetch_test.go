package fetch

import (
	"testing"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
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
