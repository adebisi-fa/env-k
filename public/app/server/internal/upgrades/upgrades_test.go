package upgrades

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/graphaction"
)

func TestSelfHostedUpgradeStubsRejectInvalidAction(t *testing.T) {
	for _, h := range []graphaction.Handler{UpgradeSelfHosted, UpgradeSelfHostedForceClear} {
		_, err := h.Update(&api.Context{}, json.RawMessage(`{}`), map[string]*db.Object{}, 100)
		var apiErr *api.Error
		if !errors.As(err, &apiErr) || apiErr.Status != 400 || apiErr.Message != "invalid action" {
			t.Fatalf("upgrade stub err = %v, want 400 invalid action", err)
		}
	}
}
