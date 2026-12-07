// Package logs ports the write half of models/logs.ts: one loggedAction row per
// (sub-)action, the transaction_ids indexes, the per-target index and the ips
// table. Summaries are omitted (the web UI-only text); everything the logs e2e
// and FETCH_LOGS read is written.
package logs

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// Params is one logged action.
type Params struct {
	C             *api.Context
	ActionType    string
	LoggableType  string
	LoggableType2 string
	LoggableType3 string
	LoggableType4 string
	ResponseType  string
	OrgID         string
	ActorID       string
	DeviceID      string
	TargetIDs     []string
	Error         *api.Error
	Extra         map[string]any
}

var mainFields = []string{
	"transactionId", "orgId", "actorId", "deviceId", "loggableType",
	"loggableType2", "loggableType3", "loggableType4", "actionType",
	"clientName", "ip", "createdAt", "id", "body",
}

var transactionFields = []string{
	"transactionId", "orgId", "actorId", "deviceId", "loggableType",
	"loggableType2", "loggableType3", "loggableType4", "actionType",
	"clientName", "ip", "createdAt",
}

// Statements builds the INSERTs for one logged action.
func Statements(p Params) []db.SqlStatement {
	c := p.C
	now := c.Now
	action := c.Action
	entry := map[string]any{
		"type":          "loggedAction",
		"id":            uid.New(),
		"transactionId": c.TransactionID,
		"orgId":         nilIfEmpty(p.OrgID),
		"actorId":       nilIfEmpty(p.ActorID),
		"deviceId":      nilIfEmpty(p.DeviceID),
		"loggableType":  p.LoggableType,
		"loggableType2": nilIfEmpty(p.LoggableType2),
		"loggableType3": nilIfEmpty(p.LoggableType3),
		"loggableType4": nilIfEmpty(p.LoggableType4),
		"actionType":    p.ActionType,
		"clientName":    nilIfEmpty(action.Meta.Client.ClientName),
		"clientVersion": nilIfEmpty(action.Meta.Client.ClientVersion),
		"responseType":  p.ResponseType,
		"ip":            c.RequestIP,
		"createdAt":     now,
		"updatedAt":     now,
	}
	if p.Error != nil {
		entry["error"] = true
		entry["errorStatus"] = p.Error.Status
		entry["errorReason"] = p.Error.Message
	}
	for k, v := range p.Extra {
		entry[k] = v
	}
	body := map[string]any{}
	for k, v := range entry {
		body[k] = v
	}
	for _, f := range mainFields {
		delete(body, f)
	}
	bodyJSON, _ := json.Marshal(body)

	col := func(name string) any {
		v, ok := entry[name]
		if !ok {
			return nil
		}
		if s, isStr := v.(string); isStr && s == "" {
			return nil
		}
		return v
	}
	mainArgs := []any{
		entry["transactionId"], col("orgId"), col("actorId"), col("deviceId"),
		col("loggableType"), col("loggableType2"), col("loggableType3"),
		col("loggableType4"), entry["actionType"],
		col("clientName"), entry["ip"], now, entry["id"], string(bodyJSON),
	}
	main := db.SqlStatement{
		Qs: "INSERT INTO logs (" + strings.Join(mainFields, ", ") + ") VALUES (" +
			placeholders(len(mainFields)) + ") ON DUPLICATE KEY UPDATE id=id",
		Qargs: mainArgs,
	}
	stmts := []db.SqlStatement{main}

	txArgs := make([]any, 0, len(transactionFields))
	for _, f := range transactionFields {
		if f == "createdAt" {
			txArgs = append(txArgs, now)
		} else {
			txArgs = append(txArgs, col(f))
		}
	}
	stmts = append(stmts, db.SqlStatement{
		Qs: "INSERT INTO transaction_ids (" + strings.Join(transactionFields, ", ") +
			") VALUES (" + placeholders(len(transactionFields)) +
			") ON DUPLICATE KEY UPDATE " + updateFromValues(transactionFields),
		Qargs: txArgs,
	})

	targets := dedupe(p.TargetIDs)
	if len(targets) > 0 {
		byTargetFields := append(append([]string{}, transactionFields...), "targetId")
		qs := "INSERT INTO transaction_ids_by_target_id (" +
			strings.Join(byTargetFields, ", ") + ") VALUES "
		args := make([]any, 0, len(byTargetFields)*len(targets))
		rows := make([]string, 0, len(targets))
		for _, tid := range targets {
			rows = append(rows, "("+placeholders(len(byTargetFields))+")")
			for _, f := range byTargetFields {
				switch f {
				case "createdAt":
					args = append(args, now)
				case "targetId":
					args = append(args, tid)
				default:
					args = append(args, col(f))
				}
			}
		}
		qs += strings.Join(rows, ",") + " AS put ON DUPLICATE KEY UPDATE " +
			updateFromPut(byTargetFields)
		stmts = append(stmts, db.SqlStatement{Qs: qs, Qargs: args})
	}

	orgID := p.OrgID
	stmts = append(stmts, db.SqlStatement{
		Qs: "INSERT INTO ips (ip, orgId, createdAt, lastRequestAt) VALUES (?, ?, ?, ?) " +
			"ON DUPLICATE KEY UPDATE lastRequestAt = ?",
		Qargs: []any{c.RequestIP, orgID, now, now, now},
	})
	return stmts
}

// ChangedIDs lists the object ids touched by a sub-action's transaction items.
// This is the generic stand-in for the TS handlers' explicit logTargetIds.
func ChangedIDs(items db.ObjectTransactionItems) []string {
	var ids []string
	for _, p := range items.Puts {
		ids = append(ids, objectID(p.Body))
	}
	for _, u := range items.Updates {
		ids = append(ids, objectID(u.Obj.Body))
	}
	for _, k := range items.SoftDeleteKeys {
		ids = append(ids, keyID(k.Skey))
	}
	for _, k := range items.HardDeleteKeys {
		ids = append(ids, keyID(k.Skey))
	}
	return dedupe(ids)
}

func objectID(body map[string]any) string {
	if s, ok := body["id"].(string); ok {
		return s
	}
	return ""
}

func keyID(skey string) string {
	parts := strings.Split(skey, "|")
	return parts[len(parts)-1]
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func dedupe(list []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func placeholders(n int) string {
	if n == 0 {
		return ""
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString("?")
	}
	return b.String()
}

func updateFromValues(fields []string) string {
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		out = append(out, f+" = VALUES("+f+")")
	}
	return strings.Join(out, ", ")
}

func updateFromPut(fields []string) string {
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		out = append(out, f+" = put."+f)
	}
	return strings.Join(out, ", ")
}

// Itoa is a tiny helper kept for errorStatus values in callers' Extra maps.
func Itoa(n int) string { return strconv.Itoa(n) }
