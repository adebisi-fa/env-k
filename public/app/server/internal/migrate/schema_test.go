package migrate

import "testing"

func TestBaselineColumnsCoversSchema(t *testing.T) {
	cols := baselineColumns()
	for _, table := range []string{"ips", "logs", "objects", "transaction_ids", "transaction_ids_by_target_id"} {
		if len(cols[table]) == 0 {
			t.Fatalf("baselineColumns missing %s", table)
		}
	}
	found := false
	for _, c := range cols["objects"] {
		if c == "pkey" {
			found = true
		}
	}
	if !found {
		t.Fatal("objects.pkey not parsed from schema.sql")
	}
}
