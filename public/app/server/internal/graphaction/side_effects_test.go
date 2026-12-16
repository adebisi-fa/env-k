package graphaction

import (
	"testing"

	"github.com/envkey/envkey/public/app/server/internal/db"
)

func TestStampUpdatedGeneratedEnvkeys(t *testing.T) {
	g := map[string]*db.Object{
		"ge": {Pkey: "org", Skey: "g|generatedEnvkey|app|part",
			Body: map[string]any{"type": "generatedEnvkey", "id": "ge"}},
	}
	stampUpdatedGeneratedEnvkeys(g, []string{"ge", "missing"}, 500)
	if g["ge"].Body["blobsUpdatedAt"] != int64(500) ||
		g["ge"].Body["updatedAt"] != int64(500) ||
		g["ge"].UpdatedAt != 500 {
		t.Fatalf("stamped object = %+v / %+v", g["ge"], g["ge"].Body)
	}
}
