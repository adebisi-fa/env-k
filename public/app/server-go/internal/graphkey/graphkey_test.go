package graphkey

import (
	"testing"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

func TestGraphKeys(t *testing.T) {
	cases := []struct {
		name       string
		got        db.DbKey
		pkey, skey string
	}{
		{"org", Org("o1"), "o1", "g|org"},
		{"orgUser", OrgUser("o1", "u1"), "o1", "g|orgUser|u1"},
		{"cliUser", CliUser("o1", "c1"), "o1", "g|cliUser|c1"},
		{"orgUserDevice", OrgUserDevice("o1", "u1", "d1"), "o1", "g|orgUserDevice|u1|d1"},
		{"orgRole", OrgRole("o1", "r1"), "o1", "g|orgRole|r1"},
		{"invite", Invite("o1", "u1", "i1"), "o1", "g|invite|u1|i1"},
		{"deviceGrant", DeviceGrant("o1", "u1", "dg1"), "o1", "g|deviceGrant|u1|dg1"},
		{"recoveryKey", RecoveryKey("o1", "u1", "rk1"), "o1", "g|recoveryKey|u1|rk1"},
		{"environment", Environment("o1", "ep1", "e1"), "o1", "g|environment|ep1|e1"},
		{"generatedEnvkey", GeneratedEnvkey("o1", "ep1", "eid"), "o1", "g|generatedEnvkey|ep1|eid"},
		{"app", App("o1", "a1"), "o1", "g|app|a1"},
		{"appUserGrant", AppUserGrant("o1", "a1", "u1", "g1"), "o1", "g|appUserGrant|a1|u1|g1"},
		{"customer", Customer("o1"), "o1", "g|customer"},
	}
	for _, c := range cases {
		if c.got.Pkey != c.pkey || c.got.Skey != c.skey {
			t.Errorf("%s = {%q,%q}, want {%q,%q}", c.name, c.got.Pkey, c.got.Skey, c.pkey, c.skey)
		}
	}
}
