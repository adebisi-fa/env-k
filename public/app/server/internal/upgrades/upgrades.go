// Package upgrades holds the community self-hosted upgrade stubs: TS registers
// both graph actions authenticated but always rejects them with 400
// "invalid action".
package upgrades

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/graphaction"
)

func invalidAction() graphaction.Handler {
	return graphaction.Handler{
		Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
			return graphaction.Result{}, api.Err("invalid action", 400)
		},
	}
}

// UpgradeSelfHosted handles UPGRADE_SELF_HOSTED.
var UpgradeSelfHosted = invalidAction()

// UpgradeSelfHostedForceClear handles UPGRADE_SELF_HOSTED_FORCE_CLEAR.
var UpgradeSelfHostedForceClear = invalidAction()
