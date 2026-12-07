package graph

import (
	"testing"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

func TestReplaceClonesNestedValues(t *testing.T) {
	nested := map[string]any{"u1": false}
	original := &db.Object{Body: map[string]any{
		"type": "rootPubkeyReplacement", "id": "r1",
		"processedAtById": nested,
	}}
	g := map[string]*db.Object{"r1": original}

	next := Replace(g, "r1")
	delete(next.Body["processedAtById"].(map[string]any), "u1")

	if _, ok := nested["u1"]; !ok {
		t.Fatal("Replace shared the nested map with the pre-action snapshot")
	}
}

func TestDeleteGraphObjectsDecrementsServerEnvkeyCount(t *testing.T) {
	g := map[string]*db.Object{
		"org": o(map[string]any{"type": "org", "id": "org", "serverEnvkeyCount": float64(3)}),
		"ge1": o(map[string]any{"type": "generatedEnvkey", "id": "ge1",
			"keyableParentType": "server"}),
		"ge2": o(map[string]any{"type": "generatedEnvkey", "id": "ge2",
			"keyableParentType": "localKey"}),
	}
	DeleteGraphObjects(g, []string{"ge1", "ge2"}, 100)

	if got := bodyInt(g["org"], "serverEnvkeyCount"); got != 2 {
		t.Errorf("serverEnvkeyCount = %d, want 2", got)
	}
}
