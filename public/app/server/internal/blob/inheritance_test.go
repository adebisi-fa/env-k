package blob

import (
	"testing"

	"github.com/envkey/envkey/public/app/server/internal/db"
)

// An inheritance override part is stored under the inheriting environment with
// the base environment appended, so fetch scopes and composites line up.
func TestInheritanceOverrideKeys(t *testing.T) {
	p := KeyParams{
		BlobType:              "env",
		EnvParentId:           "app-1",
		EnvironmentId:         "dev-1",
		EnvType:               "inheritanceOverrides",
		EnvPart:               "env",
		InheritsEnvironmentId: "prod-1",
	}
	if got, want := p.Skey(), "env|app-1|dev-1|env|inheritanceOverrides|prod-1"; got != want {
		t.Fatalf("skey = %q, want %q", got, want)
	}
	if si := p.SecondaryIndex(); si == nil || *si != "inheritanceOverrides|app-1|prod-1" {
		t.Fatalf("secondaryIndex = %v", si)
	}

	obj := &db.Object{Body: map[string]any{
		"environmentId":         "dev-1",
		"envPart":               "env",
		"inheritsEnvironmentId": "prod-1",
	}}
	if got := compositeOf(obj); got != "dev-1||env||prod-1" {
		t.Fatalf("composite = %q", got)
	}
}
