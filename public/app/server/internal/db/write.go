package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// SqlStatement is a parameterized statement (mirrors Api.Db.SqlStatement).
type SqlStatement struct {
	Qs    string
	Qargs []any
}

// Put is a writable object row: the body map plus the db columns.
type Put struct {
	Pkey, Skey              string
	Body                    map[string]any
	Data                    json.RawMessage // encrypted-blob JSON, or nil
	CreatedAt, UpdatedAt    int64
	DeletedAt               *int64
	OrderIndex              *int64
	SecondaryIndex          *string
	TertiaryIndex           *string
	ExcludeFromDeletedGraph bool
}

// Scope targets rows by pkey (optionally prefix) and skey scope prefix.
type Scope struct {
	Pkey       string
	PkeyPrefix bool
	Scope      string
}

// KeyUpdate is an update of an existing row's body/columns.
type KeyUpdate struct {
	Key DbKey
	Obj Put
}

// OrderUpdateScope sets orderIndex for all rows in a pkey+scope.
type OrderUpdateScope struct {
	Pkey, Scope string
	OrderIndex  int64
}

// ObjectTransactionItems mirrors the write-path subset of the TS type. The
// encrypted-key/blob hard-delete branches are added with the graph-key scheme
// (C3) since they need userEncryptedKeyPkey / encryptedBlobPkey / getScope.
type ObjectTransactionItems struct {
	SoftDeleteKeys                 []DbKey
	HardDeleteKeys                 []DbKey
	SoftDeleteScopes               []Scope
	HardDeleteScopes               []Scope
	HardDeleteSecondaryIndexScopes []string
	HardDeleteTertiaryIndexScopes  []string
	Puts                           []Put
	Updates                        []KeyUpdate
	OrderUpdateScopes              []OrderUpdateScope
}

// putFields is the INSERT column list (non-development form; devIndex omitted —
// it is a dev-only debug column and stays NULL).
var putFields = []string{
	"pkey", "skey", "fullKey", "body", "data", "createdAt", "updatedAt",
	"orderIndex", "secondaryIndex", "tertiaryIndex", "excludeFromDeletedGraph", "bytes",
}

// bodyJSON marshals the body map. Key ordering is handled at the action layer
// (ordered structs / ordered-map helper per design Decision #3); the db layer
// marshals the map as given.
func bodyJSON(body map[string]any) (string, error) {
	b, err := json.Marshal(body)
	return string(b), err
}

func dataStr(d json.RawMessage) (any, string) {
	if len(d) == 0 {
		return nil, ""
	}
	return any(d), string(d)
}

func putArgs(p Put) ([]any, error) {
	bodyJson, err := bodyJSON(p.Body)
	if err != nil {
		return nil, err
	}
	dataArg, dataJson := dataStr(p.Data)
	bytes := len(bodyJson) + len(dataJson) + len(p.Pkey) + len(p.Skey)
	var order any
	if p.OrderIndex != nil {
		order = *p.OrderIndex
	}
	var sec, ter any
	if p.SecondaryIndex != nil {
		sec = *p.SecondaryIndex
	}
	if p.TertiaryIndex != nil {
		ter = *p.TertiaryIndex
	}
	exclude := 0
	if p.ExcludeFromDeletedGraph {
		exclude = 1
	}
	return []any{
		p.Pkey, p.Skey, p.Pkey + "|" + p.Skey, bodyJson, dataArg,
		p.CreatedAt, p.UpdatedAt, order, sec, ter, exclude, bytes,
	}, nil
}

// bulkPutStatement mirrors db_fns.bulkPutDbStatement (INSERT ... AS put ON
// DUPLICATE KEY UPDATE).
func bulkPutStatement(objs []Put) (SqlStatement, error) {
	rows := make([]string, len(objs))
	var qargs []any
	for i, o := range objs {
		args, err := putArgs(o)
		if err != nil {
			return SqlStatement{}, err
		}
		rows[i] = "(" + placeholders(len(putFields)) + ")"
		qargs = append(qargs, args...)
	}
	var updates []string
	for _, f := range putFields {
		if f == "pkey" || f == "skey" {
			continue
		}
		updates = append(updates, f+" = put."+f)
	}
	qs := "INSERT INTO objects (" + strings.Join(putFields, ", ") + ") VALUES " +
		strings.Join(rows, ",") + " AS put ON DUPLICATE KEY UPDATE " +
		strings.Join(updates, ", ") + ";"
	return SqlStatement{Qs: qs, Qargs: qargs}, nil
}

// PutStatement mirrors db_fns.putDbStatement (single-row upsert).
func PutStatement(p Put) (SqlStatement, error) { return bulkPutStatement([]Put{p}) }

// UpdateStatement mirrors db_fns.updateDbStatement.
func UpdateStatement(key DbKey, obj Put) (SqlStatement, error) {
	bodyJson, err := bodyJSON(obj.Body)
	if err != nil {
		return SqlStatement{}, err
	}
	dataArg, dataJson := dataStr(obj.Data)
	bytes := len(bodyJson) + len(dataJson) + len(key.Pkey) + len(key.Skey)
	var order any
	if obj.OrderIndex != nil {
		order = *obj.OrderIndex
	}
	deletedAt := int64(0)
	if obj.DeletedAt != nil {
		deletedAt = *obj.DeletedAt
	}
	exclude := 0
	if obj.ExcludeFromDeletedGraph {
		exclude = 1
	}
	return SqlStatement{
		Qs: "UPDATE objects SET body = ?, data = ?, updatedAt = ?, deletedAt = ?, orderIndex = ?, excludeFromDeletedGraph = ?, bytes = ? WHERE pkey = ? AND skey = ?;",
		Qargs: []any{
			bodyJson, dataArg, obj.UpdatedAt, deletedAt, order, exclude, bytes,
			key.Pkey, key.Skey,
		},
	}, nil
}

// ObjectTransactionStatements mirrors db_fns.objectTransactionStatements for the
// key-agnostic branches (statement order preserved). Encrypted-key/blob hard
// deletes are added in C3 with the graph-key scheme.
func ObjectTransactionStatements(items ObjectTransactionItems, now int64) ([]SqlStatement, error) {
	var stmts []SqlStatement

	toPut := map[string]bool{}
	for _, o := range items.Puts {
		toPut[o.Pkey+"|"+o.Skey] = true
	}

	if len(items.HardDeleteKeys) > 0 {
		fks := filterFullKeys(items.HardDeleteKeys, toPut)
		if len(fks) > 0 {
			stmts = append(stmts, SqlStatement{
				Qs:    "DELETE FROM objects WHERE fullKey IN (" + placeholders(len(fks)) + ");",
				Qargs: toArgs(fks),
			})
		}
	}

	for _, s := range items.HardDeleteScopes {
		qs := "DELETE FROM objects WHERE "
		arg := s.Pkey
		if s.PkeyPrefix {
			qs += "pkey LIKE ?"
			arg += "%"
		} else {
			qs += "pkey = ?"
		}
		args := []any{arg}
		if s.Scope != "" {
			qs += " AND skey LIKE ?;"
			args = append(args, s.Scope+"%")
		} else {
			qs += ";"
		}
		stmts = append(stmts, SqlStatement{Qs: qs, Qargs: args})
	}

	for _, scope := range items.HardDeleteSecondaryIndexScopes {
		stmts = append(stmts, SqlStatement{Qs: "DELETE FROM objects WHERE secondaryIndex LIKE ?;", Qargs: []any{scope + "%"}})
	}
	for _, scope := range items.HardDeleteTertiaryIndexScopes {
		stmts = append(stmts, SqlStatement{Qs: "DELETE FROM objects WHERE tertiaryIndex LIKE ?;", Qargs: []any{scope + "%"}})
	}

	if len(items.SoftDeleteKeys) > 0 {
		fks := filterFullKeys(items.SoftDeleteKeys, toPut)
		if len(fks) > 0 {
			stmts = append(stmts, SqlStatement{
				Qs:    "UPDATE objects SET deletedAt = ? WHERE fullKey IN (" + placeholders(len(fks)) + ");",
				Qargs: append([]any{now}, toArgs(fks)...),
			})
		}
	}

	for _, s := range items.SoftDeleteScopes {
		qs := "UPDATE objects SET deletedAt = ? WHERE "
		arg := s.Pkey
		if s.PkeyPrefix {
			qs += "pkey LIKE ?;"
			arg += "%"
		} else {
			qs += "pkey = ?"
		}
		args := []any{now, arg}
		if s.Scope != "" {
			qs += " AND skey LIKE ?;"
			args = append(args, s.Scope+"%")
		} else {
			qs += ";"
		}
		stmts = append(stmts, SqlStatement{Qs: qs, Qargs: args})
	}

	if len(items.Puts) > 0 {
		st, err := bulkPutStatement(items.Puts)
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, st)
	}

	for _, u := range items.Updates {
		st, err := UpdateStatement(u.Key, u.Obj)
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, st)
	}

	for _, ou := range items.OrderUpdateScopes {
		stmts = append(stmts, SqlStatement{
			Qs:    "UPDATE objects SET orderIndex = ? WHERE pkey = ? AND skey LIKE ?;",
			Qargs: []any{ou.OrderIndex, ou.Pkey, ou.Scope + "%"},
		})
	}

	return stmts, nil
}

func filterFullKeys(keys []DbKey, exclude map[string]bool) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range keys {
		fk := k.Pkey + "|" + k.Skey
		if !exclude[fk] && !seen[fk] {
			seen[fk] = true
			out = append(out, fk)
		}
	}
	return out
}

// Execer is satisfied by *sql.Tx and *sql.DB.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// ExecuteTransactionStatements runs each statement on the caller's open
// transaction. The TS version concatenates statements under max_allowed_packet
// to cut round-trips; sequential exec is equivalent and simpler.
// ponytail: batch into multi-statement Exec if large graph writes get slow.
func ExecuteTransactionStatements(ctx context.Context, tx Execer, stmts []SqlStatement) error {
	for _, s := range stmts {
		if _, err := tx.ExecContext(ctx, s.Qs, s.Qargs...); err != nil {
			return err
		}
	}
	return nil
}

// Merge combines transaction items, mirroring mergeObjectTransactionItems.
func Merge(a, b ObjectTransactionItems) ObjectTransactionItems {
	a.Puts = append(a.Puts, b.Puts...)
	a.SoftDeleteKeys = append(a.SoftDeleteKeys, b.SoftDeleteKeys...)
	a.HardDeleteKeys = append(a.HardDeleteKeys, b.HardDeleteKeys...)
	a.SoftDeleteScopes = append(a.SoftDeleteScopes, b.SoftDeleteScopes...)
	a.HardDeleteScopes = append(a.HardDeleteScopes, b.HardDeleteScopes...)
	a.HardDeleteSecondaryIndexScopes = append(a.HardDeleteSecondaryIndexScopes, b.HardDeleteSecondaryIndexScopes...)
	a.HardDeleteTertiaryIndexScopes = append(a.HardDeleteTertiaryIndexScopes, b.HardDeleteTertiaryIndexScopes...)
	a.OrderUpdateScopes = append(a.OrderUpdateScopes, b.OrderUpdateScopes...)
	a.Updates = append(a.Updates, b.Updates...)
	return a
}
