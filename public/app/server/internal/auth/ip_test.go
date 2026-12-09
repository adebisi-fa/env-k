package auth

import "testing"

func TestIPMatchesAny(t *testing.T) {
	cases := []struct {
		ip    string
		list  []string
		match bool
	}{
		{"1.2.3.4", []string{"1.2.3.4"}, true},
		{"1.2.3.4", []string{"1.2.3.5"}, false},
		{"1.2.3.4", []string{"1.2.3.0/24"}, true},
		{"1.2.4.4", []string{"1.2.3.0/24"}, false},
		{"10.0.0.5", []string{"10.0.0.0/8", "192.168.1.1"}, true},
		{"2001:db8::1", []string{"2001:db8::/32"}, true},
		{"2001:db9::1", []string{"2001:db8::/32"}, false},
		{"1.2.3.4", nil, false},
		{"not-an-ip", []string{"1.2.3.4"}, false},
	}
	for _, c := range cases {
		if got := IPMatchesAny(c.ip, c.list); got != c.match {
			t.Errorf("IPMatchesAny(%q, %v) = %v, want %v", c.ip, c.list, got, c.match)
		}
	}
}

func TestAuthTokenKey(t *testing.T) {
	k := GetAuthTokenKey("org1", "user1", "dev1", "tok")
	if k.Pkey != "org1|tokens" || k.Skey != "user1|dev1|tok" {
		t.Errorf("key = {%q,%q}", k.Pkey, k.Skey)
	}
}

func TestTokenMatches(t *testing.T) {
	if !TokenMatches("abc", "abc") {
		t.Error("same tokens should match")
	}
	if TokenMatches("abc", "abd") {
		t.Error("different tokens should not match")
	}
}
