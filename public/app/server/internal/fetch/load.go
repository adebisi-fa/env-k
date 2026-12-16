package fetch

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/auth"
	"github.com/envkey/envkey/public/app/server/internal/crypto"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/logs"
	"github.com/envkey/envkey/public/app/server/internal/uid"
)

// Result is one envkey fetch lookup and its response body.
type Result struct {
	Response        map[string]any
	GeneratedEnvkey *db.Object
	Keys            []db.Object
}

func bodyStrings(v any) []string {
	switch x := v.(type) {
	case []any:
		out := make([]string, 0, len(x))
		for _, v := range x {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return x
	}
	return nil
}

// Load mirrors the fetch handler lookup/validation/response path.
func Load(ctx context.Context, q db.DBTX, envkeyIDPart, ip string) (*Result, error) {
	if envkeyIDPart == "" || strings.Contains(envkeyIDPart, "-") {
		return nil, api.Err("not found", 404)
	}
	generated, err := db.GetDBBySecondaryIndex(ctx, q, envkeyIDPart, nil, "")
	if err != nil {
		return nil, err
	}
	if generated == nil || generated.DeletedAt != nil ||
		str(generated, "envkeyIdPartHash") != crypto.Sha256(envkeyIDPart) {
		return nil, api.Err("not found", 404)
	}
	if allowedRaw, ok := generated.Body["allowedIps"]; ok && allowedRaw != nil {
		if allowed := bodyStrings(allowedRaw); allowed != nil && !auth.IPMatchesAny(ip, allowed) {
			return nil, api.Err("not found", 404)
		}
	}
	keys, err := db.Query(ctx, q, db.QueryParams{Pkey: []string{"envkey|" + envkeyIDPart}})
	if err != nil {
		return nil, err
	}
	orgID := generated.Pkey
	scopes := make([]string, 0, len(keys))
	seen := map[string]bool{}
	for i := range keys {
		envParentID := str(&keys[i], "blockId")
		if envParentID == "" {
			envParentID = str(&keys[i], "envParentId")
		}
		scope := "env|" + envParentID + "|" + str(&keys[i], "environmentId") + "|env"
		if !seen[scope] {
			seen[scope] = true
			scopes = append(scopes, scope)
		}
	}
	var blobs []db.Object
	if len(scopes) > 0 {
		blobs, err = db.Query(ctx, q, db.QueryParams{
			Pkey: []string{"encryptedBlobs|" + orgID}, Scope: scopes})
		if err != nil {
			return nil, err
		}
	}
	byComposite := map[string]*db.Object{}
	for i := range blobs {
		byComposite[Composite(&blobs[i])] = &blobs[i]
	}
	replacements, err := db.Query(ctx, q, db.QueryParams{
		Pkey: []string{orgID}, Scope: []string{"g|rootPubkeyReplacement|"},
		SortBy: "createdAt"})
	if err != nil {
		return nil, err
	}
	return &Result{
		Response:        Response(generated, keys, byComposite, replacements),
		GeneratedEnvkey: generated,
		Keys:            keys,
	}, nil
}

// fetchLogStatements mirrors fetch_handlers/fetch.ts getTargetIds +
// getHandlerContext for one fetch.
func fetchLogStatements(c *api.Context, generated *db.Object, keys []db.Object) []db.SqlStatement {
	orgID := generated.Pkey
	appID := str(generated, "appId")
	keyableParentID := str(generated, "keyableParentId")
	envkeyID := str(generated, "id")
	actorID, deviceID := keyableParentID, ""
	if str(generated, "keyableParentType") == "localKey" {
		actorID = str(generated, "userId")
		deviceID = str(generated, "deviceId")
	}
	seen := map[string]bool{}
	var targets []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			targets = append(targets, id)
		}
	}
	add(appID)
	add(keyableParentID)
	add(envkeyID)
	for i := range keys {
		key := &keys[i]
		add(str(key, "blockId"))
		add(str(key, "environmentId"))
		if userID := str(key, "userId"); userID != "" {
			if blockID := str(key, "blockId"); blockID != "" {
				add(blockID + "|" + userID)
			} else {
				add(appID + "|" + userID)
			}
		}
	}
	version := 0
	if v := c.Action.Meta.FetchServiceVersion; v != "" {
		version, _ = strconv.Atoi(v)
	}
	return logs.Statements(logs.Params{
		C: c, ActionType: "envkey/api/FETCH_ENVKEY",
		LoggableType: "fetchEnvkeyAction", ResponseType: "fetchResult",
		OrgID: orgID, ActorID: actorID, DeviceID: deviceID, TargetIDs: targets,
		Extra: map[string]any{"generatedEnvkeyId": envkeyID, "fetchServiceVersion": version},
	})
}

// FetchEnvkey handles POST /action FETCH_ENVKEY directly.
func FetchEnvkey(c *api.Context) (any, db.ObjectTransactionItems, error) {
	var p struct {
		EnvkeyIdPart string `json:"envkeyIdPart"`
	}
	if err := json.Unmarshal(c.Action.Payload, &p); err != nil {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid payload", 400)
	}
	res, err := Load(c.Ctx, c.Tx, p.EnvkeyIdPart, c.RequestIP)
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	c.LogStatements = append(c.LogStatements, fetchLogStatements(c, res.GeneratedEnvkey, res.Keys)...)
	return res.Response, db.ObjectTransactionItems{}, nil
}

// LogEnvkeyFetchAsync writes the route-level fetch log in a background
// transaction (GET/HEAD /fetch answers before logging).
type logDB interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

func LogEnvkeyFetchAsync(database logDB, generated *db.Object, keys []db.Object,
	clientName, clientVersion, fetchServiceVersion, ip string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	action := &api.Action{Type: "envkey/api/FETCH_ENVKEY"}
	action.Meta.Client.ClientName = clientName
	action.Meta.Client.ClientVersion = clientVersion
	action.Meta.FetchServiceVersion = fetchServiceVersion
	c := &api.Context{Ctx: ctx, Tx: tx, Action: action, Now: time.Now().UnixMilli(),
		RequestIP: ip, TransactionID: uid.New()}
	stmts := fetchLogStatements(c, generated, keys)
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err == nil {
		tx.Commit()
	}
}
