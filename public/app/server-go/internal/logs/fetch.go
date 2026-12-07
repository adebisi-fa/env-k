package logs

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
)

const totalCountLimit = 10000
const maxIPResults = 1000

type fetchParams struct {
	PageNum       int      `json:"pageNum"`
	PageSize      int      `json:"pageSize"`
	Scope         string   `json:"scope"`
	OrgIds        []string `json:"orgIds"`
	LoggableTypes []string `json:"loggableTypes"`
	StartsAt      *int64   `json:"startsAt"`
	EndsAt        *int64   `json:"endsAt"`
	Ips           []string `json:"ips"`
	ClientNames   []string `json:"clientNames"`
	ActionTypes   []string `json:"actionTypes"`
	TargetIds     []string `json:"targetIds"`
	Error         *bool    `json:"error"`
	SortDesc      *bool    `json:"sortDesc"`
	UserIds       []string `json:"userIds"`
	DeviceIds     []string `json:"deviceIds"`
}

// RunFetch answers FETCH_LOGS.
func RunFetch(c *api.Context, g map[string]*db.Object, payload json.RawMessage, now int64) (map[string]any, error) {
	var p fetchParams
	if err := json.Unmarshal(payload, &p); err != nil {
		return nil, api.Err("invalid payload", 400)
	}
	if len(p.UserIds) > 0 && len(p.DeviceIds) > 0 {
		return nil, api.Err("only one of userIds and deviceIds can be included in params", 400)
	}
	return fetch(c, g, &p, now)
}

func fetch(c *api.Context, g map[string]*db.Object, p *fetchParams, now int64) (map[string]any, error) {
	pageSize := p.PageSize
	if pageSize == 0 {
		pageSize = 100
	}
	if pageSize > 500 {
		pageSize = 500
	}
	sortDesc := p.SortDesc != nil && *p.SortDesc // TS: sortDesc ? DESC : ASC
	endsAt := now
	if p.EndsAt != nil {
		endsAt = *p.EndsAt
	}
	startsAt := int64(0)
	if p.StartsAt != nil {
		startsAt = *p.StartsAt
	}

	var results []txResult
	if len(p.UserIds) > 0 || len(p.DeviceIds) > 0 {
		actor, err := fetchTransactionIds(c, p, startsAt, endsAt, pageSize, "actor", sortDesc)
		if err != nil {
			return nil, err
		}
		target, err := fetchTransactionIds(c, p, startsAt, endsAt, pageSize, "target", sortDesc)
		if err != nil {
			return nil, err
		}
		results = []txResult{actor, target}
	} else {
		r, err := fetchTransactionIds(c, p, startsAt, endsAt, pageSize, "", sortDesc)
		if err != nil {
			return nil, err
		}
		results = []txResult{r}
	}

	var rows []txRow
	var totalCount int64
	var countReached bool
	for _, r := range results {
		rows = append(rows, r.ids...)
		totalCount += r.totalCount
		countReached = countReached || r.reachedLim
	}
	// merge by createdAt in the requested direction (stable, like R.sortBy)
	sort.SliceStable(rows, func(i, j int) bool {
		if sortDesc {
			return rows[i].createdAt > rows[j].createdAt
		}
		return rows[i].createdAt < rows[j].createdAt
	})
	ids := make([]string, 0, len(rows))
	seen := map[string]bool{}
	for _, r := range rows {
		if seen[r.transactionID] {
			continue
		}
		seen[r.transactionID] = true
		ids = append(ids, r.transactionID)
	}
	if len(p.TargetIds) > 0 || len(p.UserIds) > 0 || len(p.DeviceIds) > 0 {
		if len(ids) > pageSize {
			ids = ids[:pageSize]
		}
	}

	logRows, err := loadLogs(c, ids, sortDesc)
	if err != nil {
		return nil, err
	}

	resp := map[string]any{"type": "logs", "logs": logRows}
	if p.PageNum == 0 {
		if totalCount > totalCountLimit {
			totalCount = totalCountLimit
		}
		resp["totalCount"] = totalCount
		resp["countReachedLimit"] = countReached
		resp["deletedGraph"], err = deletedGraph(c, g, p.StartsAt, p.EndsAt, now)
		if err != nil {
			return nil, err
		}
		resp["ips"], err = fetchIps(c, startsAt, endsAt)
		if err != nil {
			return nil, err
		}
	}
	return resp, nil
}

type txResult struct {
	ids        []txRow
	totalCount int64
	reachedLim bool
	haveCount  bool
}

type txRow struct {
	transactionID string
	createdAt     int64
}

func fetchTransactionIds(c *api.Context, p *fetchParams, startsAt, endsAt int64, pageSize int, actorOrTarget string, sortDesc bool) (txResult, error) {
	var out txResult

	byTarget := len(p.TargetIds) > 0 ||
		(actorOrTarget == "target" && (len(p.UserIds) > 0 || len(p.DeviceIds) > 0))
	table := "transaction_ids"
	if byTarget {
		table = "transaction_ids_by_target_id"
	}

	conds, args := fetchWhere(c.OrgID(), p, startsAt, endsAt, actorOrTarget)
	where := " WHERE " + strings.Join(conds, " AND ")

	limit := pageSize
	if byTarget {
		// TS: pageSize * len(targetUserDeviceIds), the effective target/actor id
		// set (compound ids for userIds|deviceIds + targetIds)
		mult := 1
		switch {
		case actorOrTarget == "actor":
			mult = max(1, len(p.TargetIds))
		case len(p.UserIds) > 0 && len(p.TargetIds) > 0:
			mult = len(p.UserIds) * len(p.TargetIds)
		case len(p.DeviceIds) > 0 && len(p.TargetIds) > 0:
			mult = len(p.DeviceIds) * len(p.TargetIds)
		case len(p.TargetIds) > 0:
			mult = len(p.TargetIds)
		case len(p.UserIds) > 0:
			mult = len(p.UserIds)
		case len(p.DeviceIds) > 0:
			mult = len(p.DeviceIds)
		}
		limit = pageSize * mult
	}
	offset := limit * p.PageNum

	dir := "ASC"
	if sortDesc {
		dir = "DESC"
	}
	qs := "SELECT transactionId, createdAt FROM " + table + " t" + where +
		" ORDER BY createdAt " + dir + " LIMIT ? OFFSET ?"
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := c.Tx.QueryContext(c.Ctx, qs, qargs...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var r txRow
		if err := rows.Scan(&r.transactionID, &r.createdAt); err != nil {
			return out, err
		}
		out.ids = append(out.ids, r)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	if p.PageNum == 0 {
		countLimit := totalCountLimit * max(1, len(p.TargetIds))
		countQs := fmt.Sprintf(
			"SELECT COUNT(DISTINCT sub.transactionId), COUNT(sub.transactionId) >= %d FROM (SELECT transactionId FROM %s t%s LIMIT %d) AS sub",
			countLimit, table, where, countLimit)
		err = c.Tx.QueryRowContext(c.Ctx, countQs, args...).Scan(&out.totalCount, &out.reachedLim)
		if err != nil {
			return out, err
		}
		out.haveCount = true
	}
	return out, nil
}

func fetchWhere(orgID string, p *fetchParams, startsAt, endsAt int64, actorOrTarget string) ([]string, []any) {
	var conds []string
	var args []any

	loggable := p.LoggableTypes
	if len(loggable) == 0 {
		loggable = allLoggableTypes
	}
	in := func(n int) string { return "(" + strings.TrimSuffix(strings.Repeat("?,", n), ",") + ")" }
	conds = append(conds, "(t.loggableType IN "+in(len(loggable))+" OR t.loggableType2 IN "+in(len(loggable))+
		" OR t.loggableType3 IN "+in(len(loggable))+" OR t.loggableType4 IN "+in(len(loggable))+")")
	for i := 0; i < 4; i++ {
		for _, t := range loggable {
			args = append(args, t)
		}
	}

	orgs := []string{orgID}
	if p.Scope == "host" {
		orgs = p.OrgIds
		if len(orgs) == 0 {
			conds = append(conds, "t.orgId IS NULL")
		} else {
			conds = append(conds, "(t.orgId IN "+in(len(orgs))+" OR t.orgId IS NULL)")
		}
	} else {
		conds = append(conds, "t.orgId IN "+in(len(orgs)))
	}
	for _, o := range orgs {
		args = append(args, o)
	}

	if len(p.ActionTypes) > 0 {
		conds = append(conds, "t.actionType IN "+in(len(p.ActionTypes)))
		for _, a := range p.ActionTypes {
			args = append(args, a)
		}
	}
	if len(p.ClientNames) > 0 {
		conds = append(conds, "t.clientName IN "+in(len(p.ClientNames)))
		for _, n := range p.ClientNames {
			args = append(args, n)
		}
	}
	if p.Error != nil {
		if *p.Error {
			conds = append(conds, "t.error IS TRUE")
		} else {
			conds = append(conds, "t.error IS FALSE")
		}
	}

	if len(p.UserIds) > 0 {
		if actorOrTarget == "actor" {
			conds = append(conds, "t.actorId IN "+in(len(p.UserIds)))
		} else {
			conds = append(conds, "t.actorId NOT IN "+in(len(p.UserIds)))
		}
		for _, u := range p.UserIds {
			args = append(args, u)
		}
	} else if len(p.DeviceIds) > 0 {
		if actorOrTarget == "actor" {
			conds = append(conds, "t.deviceId IN "+in(len(p.DeviceIds)))
		} else {
			conds = append(conds, "t.deviceId NOT IN "+in(len(p.DeviceIds)))
		}
		for _, d := range p.DeviceIds {
			args = append(args, d)
		}
	}

	if len(p.TargetIds) > 0 {
		targets := p.TargetIds
		if actorOrTarget == "target" && len(p.UserIds) > 0 {
			targets = nil
			for _, u := range p.UserIds {
				for _, t := range p.TargetIds {
					if strings.Count(t, "|") == 1 {
						targets = append(targets, t)
					} else {
						targets = append(targets, u+"||"+t)
					}
				}
			}
		} else if actorOrTarget == "target" && len(p.DeviceIds) > 0 {
			targets = nil
			for _, d := range p.DeviceIds {
				for _, t := range p.TargetIds {
					targets = append(targets, d+"||"+t)
				}
			}
		}
		conds = append(conds, "t.targetId IN "+in(len(targets)))
		for _, t := range targets {
			args = append(args, t)
		}
	} else if actorOrTarget == "target" && len(p.UserIds) > 0 {
		conds = append(conds, "t.targetId IN "+in(len(p.UserIds)))
		for _, u := range p.UserIds {
			args = append(args, u)
		}
	} else if actorOrTarget == "target" && len(p.DeviceIds) > 0 {
		conds = append(conds, "t.targetId IN "+in(len(p.DeviceIds)))
		for _, d := range p.DeviceIds {
			args = append(args, d)
		}
	}

	if len(p.Ips) > 0 {
		conds = append(conds, "t.ip IN "+in(len(p.Ips)))
		for _, ip := range p.Ips {
			args = append(args, ip)
		}
	}
	conds = append(conds, "t.createdAt >= ?", "t.createdAt <= ?")
	args = append(args, startsAt, endsAt)
	return conds, args
}

var allLoggableTypes = []string{
	"hostAction", "authAction", "fetchMetaAction", "fetchEnvsAction",
	"fetchEnvkeyAction", "checkEnvkeyAction", "fetchLogsAction", "orgAction",
	"updateEnvsAction", "reencryptEnvsAction", "scimAction",
	"updateFirewallAction", "billingAction", "billingWebhookAction",
}

var logColumns = []string{
	"id", "transactionId", "orgId", "actorId", "deviceId", "loggableType",
	"loggableType2", "loggableType3", "loggableType4", "actionType",
	"clientName", "ip", "createdAt", "body",
}

func loadLogs(c *api.Context, transactionIDs []string, sortDesc bool) ([]map[string]any, error) {
	out := []map[string]any{}
	if len(transactionIDs) == 0 {
		return out, nil
	}
	in := "(" + strings.TrimSuffix(strings.Repeat("?,", len(transactionIDs)), ",") + ")"
	args := make([]any, 0, len(transactionIDs))
	for _, id := range transactionIDs {
		args = append(args, id)
	}
	dir := "ASC"
	if sortDesc {
		dir = "DESC"
	}
	rows, err := c.Tx.QueryContext(c.Ctx,
		"SELECT "+strings.Join(logColumns, ", ")+" FROM logs WHERE transactionId IN "+in+
			" ORDER BY createdAt "+dir, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, txID, actionType, ip, body string
		var orgID, actorID, deviceID, loggable, loggable2, loggable3, loggable4, clientName sql.NullString
		var createdAt int64
		if err := rows.Scan(&id, &txID, &orgID, &actorID, &deviceID, &loggable,
			&loggable2, &loggable3, &loggable4, &actionType, &clientName, &ip,
			&createdAt, &body); err != nil {
			return nil, err
		}
		entry := map[string]any{}
		_ = json.Unmarshal([]byte(body), &entry)
		put := func(k string, v any) {
			if v != nil {
				entry[k] = v
			}
		}
		put("id", id)
		put("transactionId", txID)
		put("orgId", nullStr(orgID))
		put("actorId", nullStr(actorID))
		put("deviceId", nullStr(deviceID))
		put("loggableType", loggable.String)
		put("loggableType2", nullStr(loggable2))
		put("loggableType3", nullStr(loggable3))
		put("loggableType4", nullStr(loggable4))
		put("actionType", actionType)
		put("clientName", nullStr(clientName))
		put("ip", ip)
		put("createdAt", createdAt)
		out = append(out, entry)
	}
	return out, rows.Err()
}

func nullStr(s sql.NullString) any {
	if !s.Valid {
		return nil
	}
	return s.String
}

func fetchIps(c *api.Context, startsAt, endsAt int64) ([]string, error) {
	rows, err := c.Tx.QueryContext(c.Ctx,
		"SELECT ip FROM ips WHERE orgId = ? AND createdAt <= ? AND lastRequestAt >= ? ORDER BY ip LIMIT ?",
		c.OrgID(), endsAt, startsAt, maxIPResults)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var ip string
		if err := rows.Scan(&ip); err != nil {
			return nil, err
		}
		out = append(out, ip)
	}
	return out, rows.Err()
}

// deletedGraph mirrors getDeletedOrgGraph + getUserGraph(includeDeleted): the
// soft-deleted graph rows in the window, merged over the active graph and
// projected to the caller's whitelisted user graph.
// DeletedGraph answers FETCH_DELETED_GRAPH.
func DeletedGraph(c *api.Context, g map[string]*db.Object, startsAt, endsAt *int64, now int64) (map[string]any, error) {
	return deletedGraph(c, g, startsAt, endsAt, now)
}

func deletedGraph(c *api.Context, g map[string]*db.Object, startsAt, endsAt *int64, now int64) (map[string]any, error) {
	start, end := int64(0), now
	if startsAt != nil {
		start = *startsAt
	}
	if endsAt != nil {
		end = *endsAt
	}
	deletedAfter := start - 1
	createdBefore := end + 1
	yes := true
	rows, err := db.Query(c.Ctx, c.Tx, db.QueryParams{
		Pkey:          []string{c.OrgID()},
		Scope:         []string{"g|"},
		Deleted:       &yes,
		DeletedAfter:  &deletedAfter,
		CreatedBefore: &createdBefore,
		DeletedGraph:  true,
	})
	if err != nil {
		return nil, err
	}
	merged := make(map[string]*db.Object, len(g)+len(rows))
	for id, o := range g {
		merged[id] = o
	}
	deletedIDs := make(map[string]bool, len(rows))
	for i := range rows {
		id, ok := rows[i].Body["id"].(string)
		if !ok {
			continue
		}
		merged[id] = &rows[i]
		deletedIDs[id] = true
	}
	deviceID := ""
	if c.Auth != nil && c.Auth.Type == "tokenAuthContext" {
		deviceID = c.Auth.DeviceID()
	}
	permitted := graph.GetUserGraphIncludingDeleted(merged, c.UserID(), deviceID)
	out := map[string]any{}
	for id := range deletedIDs {
		if body, ok := permitted[id]; ok {
			out[id] = body
		}
	}
	return out, nil
}

// CanFetchLogs mirrors authz.canFetchLogs.
func CanFetchLogs(ctx *graph.Ctx, userID, orgID string, payload json.RawMessage) bool {
	var p fetchParams
	if err := json.Unmarshal(payload, &p); err != nil {
		return false
	}
	return canFetchLogs(ctx, userID, orgID, &p)
}

func canFetchLogs(ctx *graph.Ctx, userID, orgID string, p *fetchParams) bool {
	user := ctx.G[userID]
	if user == nil {
		return false
	}
	perms := ctx.OrgPermissions(graphBodyStr(user, "orgRoleId"))
	hostScope := len(p.LoggableTypes) == 0 && !(len(p.OrgIds) == 1 && p.OrgIds[0] == orgID)
	if len(p.LoggableTypes) == 0 && hostScope {
		return perms["self_hosted_read_host_logs"]
	}
	if len(p.LoggableTypes) == 0 && !hostScope {
		return perms["org_read_logs"]
	}
	if perms["org_read_logs"] {
		return true
	}
	if (len(p.UserIds) > 0 || len(p.DeviceIds) > 0) && len(p.TargetIds) == 0 {
		return false
	}
	if len(p.TargetIds) > 0 {
		for _, targetID := range p.TargetIds {
			target := ctx.G[targetID]
			if target == nil {
				parts := strings.Split(targetID, "|")
				target = ctx.G[parts[0]]
			}
			if target == nil {
				return false
			}
			switch graphBodyStr(target, "type") {
			case "cliUser", "orgUser":
				return perms["org_read_logs"]
			case "environment":
				parent := graphBodyStr(target, "envParentId")
				return ctx.EnvParentPermissions(parent, userID)["app_read_logs"]
			case "block", "app":
				return ctx.EnvParentPermissions(targetID, userID)["app_read_logs"]
			default:
				return false
			}
		}
	}
	return true
}

func graphBodyStr(o *db.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Body[k].(string)
	return s
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
