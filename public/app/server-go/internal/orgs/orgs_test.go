package orgs

import (
	"testing"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

func TestDeleteOrgOnlyDeletesItsOwnEnvkeys(t *testing.T) {
	org := &db.Object{Body: map[string]any{"type": "org", "id": "org1"}}
	g := map[string]*db.Object{
		"org1": org,
		"ge1": {Body: map[string]any{"type": "generatedEnvkey", "id": "ge1",
			"envkeyIdPart": "part1"}},
		"ge2": {Body: map[string]any{"type": "generatedEnvkey", "id": "ge2",
			"envkeyIdPart": "part2"}},
	}
	c := &api.Context{Auth: &auth.Context{Org: org}}

	res, err := DeleteOrg.Update(c, nil, g, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range res.Items.HardDeleteScopes {
		got = append(got, s.Pkey)
	}
	want := map[string]bool{"envkey|part1": true, "envkey|part2": true}
	for _, pkey := range got {
		if pkey == "envkey|" {
			t.Fatal("DELETE_ORG still uses the global envkey| prefix")
		}
		delete(want, pkey)
	}
	if len(want) != 0 {
		t.Fatalf("missing per-envkey deletes: %v (got %v)", want, got)
	}
}
