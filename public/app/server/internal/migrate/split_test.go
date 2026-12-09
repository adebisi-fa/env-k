package migrate

import "testing"

func TestSplitStatements(t *testing.T) {
	body := `-- dead index; note the semicolon
ALTER TABLE logs
  DROP INDEX a,
  DROP INDEX b;

-- second; comment
ALTER TABLE objects ADD INDEX c (id);

`
	got := splitStatements(body)
	if len(got) != 2 {
		t.Fatalf("got %d statements: %#v", len(got), got)
	}
	if got[0] != "ALTER TABLE logs\n  DROP INDEX a,\n  DROP INDEX b" {
		t.Errorf("stmt0 = %q", got[0])
	}
	if got[1] != "ALTER TABLE objects ADD INDEX c (id)" {
		t.Errorf("stmt1 = %q", got[1])
	}
}
