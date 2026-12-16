package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/graphaction"
	"github.com/envkey/envkey/public/app/server/internal/upgrades"
)

func TestAuthenticatedRouteRejectsMissingAuthIntegration(t *testing.T) {
	if os.Getenv("DB_INTEGRATION") == "" {
		t.Skip("set DB_INTEGRATION=1 + DATABASE_* env to run against a live MySQL")
	}
	pool, err := db.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	h := Handler(pool, &api.Env{}, map[string]api.Route{
		"UPGRADE_SELF_HOSTED": {Authenticated: true, Handler: graphaction.Single(map[string]graphaction.Handler{
			"UPGRADE_SELF_HOSTED": upgrades.UpgradeSelfHosted,
		})},
		"UPGRADE_SELF_HOSTED_FORCE_CLEAR": {Authenticated: true, Handler: graphaction.Single(map[string]graphaction.Handler{
			"UPGRADE_SELF_HOSTED_FORCE_CLEAR": upgrades.UpgradeSelfHostedForceClear,
		})},
	}, "")
	for _, action := range []string{"UPGRADE_SELF_HOSTED", "UPGRADE_SELF_HOSTED_FORCE_CLEAR"} {
		body := `{"type":"envkey/api/` + action + `","payload":{},"meta":{}}`
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/action", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s status = %d, want 401: %s", action, rec.Code, rec.Body.String())
		}
		var parsed map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
			t.Fatal(err)
		}
		errObj, _ := parsed["error"].(map[string]any)
		msg, _ := errObj["message"].(string)
		if !strings.HasPrefix(msg, "Authentication failed (") {
			t.Fatalf("%s error message = %q", action, msg)
		}
	}
}
