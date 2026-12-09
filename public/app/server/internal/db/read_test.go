package db

import (
	"fmt"
	"testing"
)

// The read path is a deterministic SQL builder; this pins the generated
// statement + args to the strings db_fns.ts produces, so a builder regression
// fails without needing a live DB.

func argsStr(args []any) string {
	out := ""
	for i, a := range args {
		if i > 0 {
			out += "|"
		}
		out += fmt.Sprintf("%v", a)
	}
	return out
}

func ptr[T any](v T) *T { return &v }

func TestBuildGetSQL(t *testing.T) {
	cases := []struct {
		name      string
		key       DbKey
		secondary string
		bySecond  bool
		deleted   *bool
		want      string
		wantArgs  string
	}{
		{
			name:     "by pkey/skey",
			key:      DbKey{Pkey: "org1", Skey: "g|app|a1"},
			want:     "SELECT pkey, skey, body, data, createdAt, updatedAt, deletedAt, orderIndex, secondaryIndex, tertiaryIndex from objects WHERE pkey = ? AND skey = ? ORDER BY createdAt DESC;",
			wantArgs: "org1|g|app|a1",
		},
		{
			name:     "active only",
			key:      DbKey{Pkey: "org1", Skey: "s"},
			deleted:  ptr(false),
			want:     "SELECT pkey, skey, body, data, createdAt, updatedAt, deletedAt, orderIndex, secondaryIndex, tertiaryIndex from objects WHERE pkey = ? AND skey = ? AND deletedAt = 0 ORDER BY createdAt DESC;",
			wantArgs: "org1|s",
		},
		{
			name:      "by secondaryIndex",
			secondary: "email:x@y.com",
			bySecond:  true,
			want:      "SELECT pkey, skey, body, data, createdAt, updatedAt, deletedAt, orderIndex, secondaryIndex, tertiaryIndex from objects WHERE secondaryIndex = ? ORDER BY createdAt DESC;",
			wantArgs:  "email:x@y.com",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			qs, args := buildGetSQL(tc.key, tc.secondary, tc.bySecond, tc.deleted, "")
			if qs != tc.want {
				t.Errorf("sql:\n got %q\nwant %q", qs, tc.want)
			}
			if got := argsStr(args); got != tc.wantArgs {
				t.Errorf("args: got %q want %q", got, tc.wantArgs)
			}
		})
	}
}

func TestBuildQuerySQL(t *testing.T) {
	const sel = "SELECT pkey,skey,body,createdAt,updatedAt,deletedAt,orderIndex,secondaryIndex,tertiaryIndex,data from objects WHERE "
	const selNoData = "SELECT pkey,skey,body,createdAt,updatedAt,deletedAt,orderIndex,secondaryIndex,tertiaryIndex from objects WHERE "

	cases := []struct {
		name     string
		p        QueryParams
		want     string
		wantArgs string
	}{
		{
			name:     "single pkey active",
			p:        QueryParams{Pkey: []string{"org1"}},
			want:     sel + "pkey = ? AND deletedAt = 0;",
			wantArgs: "org1",
		},
		{
			name:     "deleted false is active",
			p:        QueryParams{Pkey: []string{"org1"}, Deleted: ptr(false)},
			want:     sel + "pkey = ? AND deletedAt = 0;",
			wantArgs: "org1",
		},
		{
			name:     "pkey + scope LIKE",
			p:        QueryParams{Pkey: []string{"org1"}, Scope: []string{"g|app"}},
			want:     sel + "pkey = ? AND skey LIKE ? AND deletedAt = 0;",
			wantArgs: "org1|g|app%",
		},
		{
			name:     "scope exact ($)",
			p:        QueryParams{Scope: []string{"g|org$"}},
			want:     sel + "skey = ? AND deletedAt = 0;",
			wantArgs: "g|org",
		},
		{
			name:     "pkey array",
			p:        QueryParams{Pkey: []string{"a", "b"}},
			want:     sel + "(pkey = ? OR pkey = ?) AND deletedAt = 0;",
			wantArgs: "a|b",
		},
		{
			name:     "sortBy limit offset",
			p:        QueryParams{Pkey: []string{"org1"}, SortBy: "orderIndex,createdAt", Limit: 10, Offset: 5},
			want:     sel + "pkey = ? AND deletedAt = 0 ORDER BY orderIndex,createdAt ASC LIMIT 10 OFFSET 5;",
			wantArgs: "org1",
		},
		{
			name:     "deleted with graph filter",
			p:        QueryParams{Pkey: []string{"org1"}, Deleted: ptr(true), DeletedAfter: ptr(int64(100)), DeletedGraph: true},
			want:     sel + "pkey = ? AND deletedAt > ? AND excludeFromDeletedGraph = ?;",
			wantArgs: "org1|100|0",
		},
		{
			name:     "secondaryIndex IN",
			p:        QueryParams{Pkey: []string{"org1"}, SecondaryIndex: IndexFilter{Set: true, Values: []string{"x", "y"}}},
			want:     sel + "pkey = ? AND deletedAt = 0 AND secondaryIndex IN (?,?);",
			wantArgs: "org1|x|y",
		},
		{
			name: "pkeysWithScopes",
			p: QueryParams{PkeysWithScopes: []PkeyScope{
				{Pkey: "a", Scope: "g|"}, {Pkey: "b", Scope: "g|"},
			}},
			want:     sel + "(pkey IN (?,?) AND (skey LIKE ?)) AND deletedAt = 0;",
			wantArgs: "a|b|g|%",
		},
		{
			name:     "omitData",
			p:        QueryParams{Pkey: []string{"org1"}, OmitData: true},
			want:     selNoData + "pkey = ? AND deletedAt = 0;",
			wantArgs: "org1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			qs, args := buildQuerySQL(tc.p)
			if qs != tc.want {
				t.Errorf("sql:\n got %q\nwant %q", qs, tc.want)
			}
			if got := argsStr(args); got != tc.wantArgs {
				t.Errorf("args: got %q want %q", got, tc.wantArgs)
			}
		})
	}
}
