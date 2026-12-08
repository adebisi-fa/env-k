package socket

import "testing"

func TestStaleConnectionDoesNotClearReplacement(t *testing.T) {
	old := &deviceConn{orgID: "org", userID: "u", deviceID: "d"}
	fresh := &deviceConn{orgID: "org", userID: "u", deviceID: "d"}
	s := &socketServer{
		userConnections: map[string]map[string]map[string]*deviceConn{
			"org": {"u": {"d": fresh}},
		},
		byDevice: map[string]*deviceConn{"d": fresh},
	}
	s.clearDevice(old)
	if s.byDevice["d"] != fresh || s.userConnections["org"]["u"]["d"] != fresh {
		t.Fatal("stale socket evicted the replacement connection")
	}

	e := &envkeyConn{orgID: "org", generatedEnvkeyID: "ge", connectionID: "c"}
	s.envkeyConnections = map[string]map[string]map[string]*envkeyConn{
		"org": {"ge": {"c": e}},
	}
	s.byConnection = map[string]*envkeyConn{"c": e}
	s.clearEnvkey(e)
	if len(s.byConnection) != 0 || len(s.envkeyConnections["org"]) != 0 {
		t.Fatal("clearEnvkey left entries behind")
	}
}
