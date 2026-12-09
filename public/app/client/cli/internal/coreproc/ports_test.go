package coreproc

import "testing"

func TestDefaultPortsMatchProtocol(t *testing.T) {
	got := DefaultPorts()
	if got.Main != 19047 || got.WS != 19048 || got.Status != 19049 {
		t.Fatalf("DefaultPorts() = %+v", got)
	}
	if got.MainURL() != "http://localhost:19047" {
		t.Fatalf("MainURL() = %q", got.MainURL())
	}
}

func TestDefaultPortsEnvOverride(t *testing.T) {
	t.Setenv("ENVK_CORE_PROC_MAIN_PORT", "29047")
	t.Setenv("ENVK_CORE_PROC_WS_PORT", "29048")
	t.Setenv("ENVK_CORE_PROC_STATUS_PORT", "29049")
	got := DefaultPorts()
	if got.Main != 29047 || got.WS != 29048 || got.Status != 29049 {
		t.Fatalf("DefaultPorts() with env = %+v", got)
	}
	t.Setenv("ENVK_CORE_PROC_MAIN_PORT", "not-a-port")
	if got := DefaultPorts(); got.Main != 19047 {
		t.Fatalf("invalid override should fall back: %+v", got)
	}
}

func TestVersionIsOlderMatchesTSSemverGuard(t *testing.T) {
	cases := []struct {
		running, own string
		want         bool
	}{
		{"1.0.0", "2.5.0", true},
		{"2.4.9", "2.5.0", true},
		{"1.0.0-beta", "2.5.0", true},
		{"2.5.0", "2.5.0", false},
		{"3.0.0", "2.5.0", false},
		{"2.10.0", "2.9.0", false},
		{"2.5", "2.5.0", false},
		{"garbage", "2.5.0", false},
		{"v2.5.0", "2.5.0", false}, // TS semver.valid rejects the v prefix
	}
	for _, tc := range cases {
		if got := VersionIsOlder(tc.running, tc.own); got != tc.want {
			t.Errorf("VersionIsOlder(%q, %q) = %v, want %v", tc.running, tc.own, got, tc.want)
		}
	}
}
