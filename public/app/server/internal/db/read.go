package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
)

// DBTX lets the read functions run on a pool or an open transaction
// (both *sql.DB and *sql.Tx satisfy it).
type DBTX interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// DbKey identifies an object row (mirrors Api.Db.DbKey).
type DbKey struct {
	Pkey, Skey string
	// SecondaryIndex is the graph object's last id, the column every graph-keyed
	// row is also indexed by (graph_key.ts sets it from the trailing id).
	SecondaryIndex string
}

// Object is a decoded `objects` row: the parsed body plus the db columns
// (mirrors the TS `{...JSON.parse(body), pkey, skey, ...}` spread).
type Object struct {
	Pkey           string
	Skey           string
	Body           map[string]any
	Data           json.RawMessage // encrypted-blob JSON, or nil
	CreatedAt      int64
	UpdatedAt      int64
	DeletedAt      *int64
	OrderIndex     *int64
	SecondaryIndex *string
	TertiaryIndex  *string
	// FromDB marks objects decoded from a row. The TS query spreads the raw
	// deletedAt column onto every row, so live objects serialize deletedAt: 0;
	// graph objects created in an action do not.
	FromDB bool
}

// IndexFilter models the TS `string | string[] | null` index params:
// zero value = not set; IsNull = `IS NULL`; one of Value / Values set.
type IndexFilter struct {
	Set    bool
	IsNull bool
	Value  string
	Values []string
}

// QueryParams mirrors the read-path subset of Api.Db.QueryParams.
type QueryParams struct {
	Pkey            []string
	PkeyScope       string
	Scope           []string
	PkeysWithScopes []PkeyScope
	Limit           int
	Offset          int
	Deleted         *bool // nil = active only (deletedAt = 0); true = deletedAt > 0
	CreatedBefore   *int64
	CreatedAfter    *int64
	DeletedBefore   *int64
	DeletedAfter    *int64
	UpdatedAfter    *int64
	UpdatedBefore   *int64
	DeletedGraph    bool
	SortBy          string
	SortDesc        bool
	OmitData        bool
	SecondaryIndex  IndexFilter
	TertiaryIndex   IndexFilter
	LockType        string
}

type PkeyScope struct {
	Pkey  string
	Scope string
}

// getFields / queryFields mirror the two distinct SELECT lists in db_fns.ts.
const getFields = "pkey, skey, body, data, createdAt, updatedAt, deletedAt, orderIndex, secondaryIndex, tertiaryIndex"

// buildGetSQL mirrors db_fns.getDb. key is (pkey,skey); secondaryIndex selects by index instead.
func buildGetSQL(key DbKey, secondaryIndex string, bySecondary bool, deleted *bool, lockType string) (string, []any) {
	var qs string
	var args []any
	if bySecondary {
		qs = "SELECT " + getFields + " from objects WHERE secondaryIndex = ?"
		args = append(args, secondaryIndex)
	} else {
		qs = "SELECT " + getFields + " from objects WHERE pkey = ? AND skey = ?"
		args = append(args, key.Pkey, key.Skey)
	}
	if deleted != nil {
		if *deleted {
			qs += " AND deletedAt > 0"
		} else {
			qs += " AND deletedAt = 0"
		}
	}
	qs += " ORDER BY createdAt DESC"
	if lockType != "" {
		qs += " " + lockType
	}
	return qs + ";", args
}

// buildQuerySQL mirrors db_fns.query's SQL construction exactly (clause order +
// arg order), so the generated statement matches the TS server byte-for-byte.
func buildQuerySQL(p QueryParams) (string, []any) {
	fields := []string{"pkey", "skey", "body", "createdAt", "updatedAt", "deletedAt", "orderIndex", "secondaryIndex", "tertiaryIndex"}
	if !p.OmitData {
		fields = append(fields, "data")
	}
	qs := "SELECT " + strings.Join(fields, ",") + " from objects WHERE "
	var args []any

	if len(p.PkeysWithScopes) > 0 {
		pkeys := uniq(pkeysOf(p.PkeysWithScopes))
		scopes := uniq(scopesOf(p.PkeysWithScopes))
		qs += "(pkey IN (" + placeholders(len(pkeys)) + ") AND (" + inOrLike(scopes) + "))"
		for _, pk := range pkeys {
			args = append(args, pk)
		}
		for _, s := range scopes {
			args = append(args, s+"%")
		}
	} else {
		// TS distinguishes a scalar pkey/scope (no parens) from an array (parens).
		// A single-element slice is passed as a scalar by callers, so length 1
		// takes the scalar form.
		if len(p.Pkey) == 1 {
			qs += "pkey = ?"
			args = append(args, p.Pkey[0])
		} else if len(p.Pkey) > 1 {
			qs += "(" + eqOr("pkey", len(p.Pkey)) + ")"
			for _, s := range p.Pkey {
				args = append(args, s)
			}
		} else if p.PkeyScope != "" {
			qs += "pkey LIKE ?"
			args = append(args, p.PkeyScope+"%")
		}
		if len(p.Scope) > 0 {
			if len(p.Pkey) > 0 || p.PkeyScope != "" {
				qs += " AND "
			}
			if len(p.Scope) == 1 {
				if strings.HasSuffix(p.Scope[0], "$") {
					qs += "skey = ?"
				} else {
					qs += "skey LIKE ?"
				}
				args = append(args, scopeArg(p.Scope[0]))
			} else {
				qs += "(" + scopeOrLike(len(p.Scope)) + ")"
				for _, s := range p.Scope {
					args = append(args, scopeArg(s))
				}
			}
		}
	}

	if p.CreatedBefore != nil {
		qs += " AND createdAt < ?"
		args = append(args, *p.CreatedBefore)
	}
	if p.CreatedAfter != nil {
		qs += " AND createdAt > ?"
		args = append(args, *p.CreatedAfter)
	}

	if p.Deleted != nil && *p.Deleted {
		qs += " AND deletedAt > ?"
		var da int64
		if p.DeletedAfter != nil {
			da = *p.DeletedAfter
		}
		args = append(args, da)
		if p.DeletedBefore != nil {
			qs += " AND deletedAt < ?"
			args = append(args, *p.DeletedBefore)
		}
		if p.DeletedGraph {
			qs += " AND excludeFromDeletedGraph = ?"
			args = append(args, 0)
		}
	} else {
		// deleted === false behaves like undefined in the TS: only deletedAt = 0
		qs += " AND deletedAt = 0"
	}

	if p.UpdatedAfter != nil {
		qs += " AND updatedAt > ?"
		args = append(args, *p.UpdatedAfter)
	}
	if p.UpdatedBefore != nil {
		qs += " AND updatedAt < ?"
		args = append(args, *p.UpdatedBefore)
	}

	qs, args = appendIndex(qs, args, "secondaryIndex", p.SecondaryIndex)
	qs, args = appendIndex(qs, args, "tertiaryIndex", p.TertiaryIndex)

	if p.SortBy != "" {
		order := "ASC"
		if p.SortDesc {
			order = "DESC"
		}
		qs += " ORDER BY " + p.SortBy + " " + order
	}
	if p.Limit != 0 {
		qs += " LIMIT " + strconv.Itoa(p.Limit)
	}
	if p.Offset != 0 {
		qs += " OFFSET " + strconv.Itoa(p.Offset)
	}
	if p.LockType != "" {
		qs += " " + p.LockType
	}
	return qs + ";", args
}

// scopeArg: a trailing "$" means exact match (no % wildcard).
func scopeArg(s string) string {
	if strings.HasSuffix(s, "$") {
		return strings.TrimSuffix(s, "$")
	}
	return s + "%"
}

// scopeOrLike builds the OR-joined skey predicates for a scope array.
func scopeOrLike(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = "skey LIKE ?"
	}
	return strings.Join(parts, " OR ")
}

// inOrLike builds "skey LIKE ? OR ..." for pkeysWithScopes scopes.
func inOrLike(scopes []string) string {
	return scopeOrLike(len(scopes))
}

func eqOr(col string, n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = col + " = ?"
	}
	return strings.Join(parts, " OR ")
}

func placeholders(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = "?"
	}
	return strings.Join(parts, ",")
}

func appendIndex(qs string, args []any, col string, f IndexFilter) (string, []any) {
	if !f.Set {
		return qs, args
	}
	if f.IsNull {
		return qs + " AND " + col + " IS NULL", args
	}
	if len(f.Values) > 0 {
		return qs + " AND " + col + " IN (" + placeholders(len(f.Values)) + ")", append(args, toArgs(f.Values)...)
	}
	return qs + " AND " + col + " = ?", append(args, f.Value)
}

func toArgs(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func pkeysOf(ps []PkeyScope) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Pkey
	}
	return out
}

func scopesOf(ps []PkeyScope) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Scope
	}
	return out
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// GetDB reads a single row by (pkey,skey). Returns nil when absent.
func GetDB(ctx context.Context, db DBTX, key DbKey, deleted *bool, lockType string) (*Object, error) {
	qs, args := buildGetSQL(key, "", false, deleted, lockType)
	return queryOne(ctx, db, qs, args)
}

// GetDBBySecondaryIndex reads a single row by secondaryIndex.
func GetDBBySecondaryIndex(ctx context.Context, db DBTX, secondaryIndex string, deleted *bool, lockType string) (*Object, error) {
	qs, args := buildGetSQL(DbKey{}, secondaryIndex, true, deleted, lockType)
	return queryOne(ctx, db, qs, args)
}

// Query runs a query-params read and returns the decoded rows.
func Query(ctx context.Context, db DBTX, p QueryParams) ([]Object, error) {
	qs, args := buildQuerySQL(p)
	rows, err := db.QueryContext(ctx, qs, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Object
	for rows.Next() {
		o, err := scanQueryRow(rows, !p.OmitData)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

func queryOne(ctx context.Context, db DBTX, qs string, args []any) (*Object, error) {
	rows, err := db.QueryContext(ctx, qs, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	o, err := scanGetRow(rows)
	if err != nil {
		return nil, err
	}
	return o, rows.Err()
}

// scanGetRow decodes a getDb row: pkey, skey, body, data, createdAt, updatedAt,
// deletedAt, orderIndex, secondaryIndex, tertiaryIndex (data is 4th).
func scanGetRow(rows *sql.Rows) (*Object, error) {
	var (
		o                             Object
		body                          string
		dataCol                       sql.NullString
		deletedAt, orderIndex         sql.NullInt64
		secondaryIndex, tertiaryIndex sql.NullString
	)
	cols := []any{&o.Pkey, &o.Skey, &body, &dataCol, &o.CreatedAt, &o.UpdatedAt, &deletedAt, &orderIndex, &secondaryIndex, &tertiaryIndex}
	if err := rows.Scan(cols...); err != nil {
		return nil, err
	}
	var err error
	if o.Body, err = decodeBody(body); err != nil {
		return nil, err
	}
	if dataCol.Valid {
		o.Data = json.RawMessage(dataCol.String)
	}
	applyNulls(&o, deletedAt, orderIndex, secondaryIndex, tertiaryIndex)
	return &o, nil
}

// scanQueryRow decodes a query row: pkey, skey, body, createdAt, updatedAt,
// deletedAt, orderIndex, secondaryIndex, tertiaryIndex, [data last if selected].
func scanQueryRow(rows *sql.Rows, withData bool) (*Object, error) {
	var (
		o                                      Object
		body                                   string
		deletedAt, orderIndex                  sql.NullInt64
		secondaryIndex, tertiaryIndex, dataCol sql.NullString
	)
	cols := []any{&o.Pkey, &o.Skey, &body, &o.CreatedAt, &o.UpdatedAt, &deletedAt, &orderIndex, &secondaryIndex, &tertiaryIndex}
	if withData {
		cols = append(cols, &dataCol)
	}
	if err := rows.Scan(cols...); err != nil {
		return nil, err
	}
	var err error
	if o.Body, err = decodeBody(body); err != nil {
		return nil, err
	}
	if dataCol.Valid {
		o.Data = json.RawMessage(dataCol.String)
	}
	applyNulls(&o, deletedAt, orderIndex, secondaryIndex, tertiaryIndex)
	return &o, nil
}

func applyNulls(o *Object, deletedAt, orderIndex sql.NullInt64, secondaryIndex, tertiaryIndex sql.NullString) {
	o.FromDB = true
	// deletedAt 0 means active (the TS checks truthiness); keep it nil so
	// `DeletedAt != nil` reads as `deletedAt` in the ported checks.
	if deletedAt.Valid && deletedAt.Int64 != 0 {
		v := deletedAt.Int64
		o.DeletedAt = &v
	}
	if orderIndex.Valid {
		v := orderIndex.Int64
		o.OrderIndex = &v
	}
	if secondaryIndex.Valid {
		v := secondaryIndex.String
		o.SecondaryIndex = &v
	}
	if tertiaryIndex.Valid {
		v := tertiaryIndex.String
		o.TertiaryIndex = &v
	}
}

// opaqueBodyKeys are body values the client hashes or verifies byte-for-byte
// (identityHash hashes JSON.stringify(pubkey); the trusted root is signature
// checked). The TS server round-trips the stored JSON string, so key order is
// whatever the writer sent; decoding into a map would re-sort keys, so these
// keys are kept as raw bytes and re-emitted verbatim.
var opaqueBodyKeys = []string{"pubkey", "signedTrustedRoot", "encryptedPrivkey",
	"encryptedByPubkey", "encryptedByTrustChain"}

func decodeBody(body string) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		return nil, err
	}
	for _, k := range opaqueBodyKeys {
		if v, ok := raw[k]; ok {
			m[k] = json.RawMessage(v)
		}
	}
	return m, nil
}
