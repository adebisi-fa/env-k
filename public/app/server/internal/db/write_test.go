package db

import (
	"encoding/json"
	"testing"
)

func TestPutStatementSQL(t *testing.T) {
	st, err := PutStatement(Put{
		Pkey: "p", Skey: "s",
		Body:      map[string]any{"a": 1},
		CreatedAt: 1, UpdatedAt: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "INSERT INTO objects (pkey, skey, fullKey, body, data, createdAt, updatedAt, orderIndex, secondaryIndex, tertiaryIndex, excludeFromDeletedGraph, bytes) VALUES (?,?,?,?,?,?,?,?,?,?,?,?) AS put ON DUPLICATE KEY UPDATE fullKey = put.fullKey, body = put.body, data = put.data, createdAt = put.createdAt, updatedAt = put.updatedAt, orderIndex = put.orderIndex, secondaryIndex = put.secondaryIndex, tertiaryIndex = put.tertiaryIndex, excludeFromDeletedGraph = put.excludeFromDeletedGraph, bytes = put.bytes;"
	if st.Qs != want {
		t.Errorf("qs:\n got %q\nwant %q", st.Qs, want)
	}
	// args: pkey, skey, fullKey, body, data(nil), createdAt, updatedAt, order(nil), sec(nil), ter(nil), exclude(0), bytes
	if st.Qargs[0] != "p" || st.Qargs[1] != "s" || st.Qargs[2] != "p|s" {
		t.Errorf("key args = %v", st.Qargs[:3])
	}
	if st.Qargs[3] != `{"a":1}` {
		t.Errorf("body arg = %v", st.Qargs[3])
	}
	if st.Qargs[4] != nil {
		t.Errorf("data arg = %v, want nil", st.Qargs[4])
	}
	// bytes = len(`{"a":1}`)=7 + 0 + len("p")=1 + len("s")=1 = 9
	if st.Qargs[11] != 9 {
		t.Errorf("bytes arg = %v, want 9", st.Qargs[11])
	}
}

func TestUpdateStatementSQL(t *testing.T) {
	st, err := UpdateStatement(DbKey{Pkey: "p", Skey: "s"}, Put{
		Body: map[string]any{"x": "y"}, UpdatedAt: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "UPDATE objects SET body = ?, data = ?, updatedAt = ?, deletedAt = ?, orderIndex = ?, excludeFromDeletedGraph = ?, bytes = ? WHERE pkey = ? AND skey = ?;"
	if st.Qs != want {
		t.Errorf("qs:\n got %q\nwant %q", st.Qs, want)
	}
	if st.Qargs[2] != int64(5) || st.Qargs[3] != int64(0) {
		t.Errorf("updatedAt/deletedAt args = %v/%v", st.Qargs[2], st.Qargs[3])
	}
}

func TestObjectTransactionStatementsOrder(t *testing.T) {
	items := ObjectTransactionItems{
		HardDeleteKeys:    []DbKey{{Pkey: "h", Skey: "1"}},
		SoftDeleteKeys:    []DbKey{{Pkey: "s", Skey: "1"}},
		Puts:              []Put{{Pkey: "p", Skey: "1", Body: map[string]any{"a": 1}, CreatedAt: 1, UpdatedAt: 2}},
		Updates:           []KeyUpdate{{Key: DbKey{Pkey: "u", Skey: "1"}, Obj: Put{Body: map[string]any{"b": 2}, UpdatedAt: 3}}},
		OrderUpdateScopes: []OrderUpdateScope{{Pkey: "o", Scope: "g|app", OrderIndex: 7}},
	}
	stmts, err := ObjectTransactionStatements(items, 1000)
	if err != nil {
		t.Fatal(err)
	}
	// order: hardDeleteKeys, softDeleteKeys, puts, updates, orderUpdateScopes
	if len(stmts) != 5 {
		t.Fatalf("expected 5 statements, got %d", len(stmts))
	}
	if stmts[0].Qs != "DELETE FROM objects WHERE fullKey IN (?);" {
		t.Errorf("stmt0 = %q", stmts[0].Qs)
	}
	if stmts[1].Qs != "UPDATE objects SET deletedAt = ? WHERE fullKey IN (?);" {
		t.Errorf("stmt1 = %q", stmts[1].Qs)
	}
	if !json.Valid([]byte("{}")) {
		t.Fatal("json.Valid broken")
	}
	if stmts[4].Qs != "UPDATE objects SET orderIndex = ? WHERE pkey = ? AND skey LIKE ?;" {
		t.Errorf("stmt4 = %q", stmts[4].Qs)
	}
}
