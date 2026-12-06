package clitable

import "testing"

// Exact capture from scripts/parity/fixtures/accounts/device-settings (the
// non-TTY/no-color oracle): fixed widths, center alignment, one colSpan title.
func TestDeviceSettingsTable(t *testing.T) {
	table := &Table{
		ColWidths: []int{22, 53},
		ColAligns: []Align{AlignLeft, AlignCenter},
		Rows: [][]Cell{
			{{Content: "Device Settings", ColSpan: 2}},
			{{Content: "Default Device Name"}, {Content: "envkey-parity"}},
			{{Content: "Has Passphrase"}, {Content: "no"}},
			{{Content: "Inactivity Lockout"}, {Content: "none"}},
			{{Content: "Default Account"}, {Content: "Parity Org - parity-admin@parity.local"}},
		},
	}
	want := "" +
		"┌────────────────────────────────────────────────────────────────────────────┐\n" +
		"│ Device Settings                                                            │\n" +
		"├──────────────────────┬─────────────────────────────────────────────────────┤\n" +
		"│ Default Device Name  │                    envkey-parity                    │\n" +
		"├──────────────────────┼─────────────────────────────────────────────────────┤\n" +
		"│ Has Passphrase       │                         no                          │\n" +
		"├──────────────────────┼─────────────────────────────────────────────────────┤\n" +
		"│ Inactivity Lockout   │                        none                         │\n" +
		"├──────────────────────┼─────────────────────────────────────────────────────┤\n" +
		"│ Default Account      │       Parity Org - parity-admin@parity.local        │\n" +
		"└──────────────────────┴─────────────────────────────────────────────────────┘"
	if got := table.String(); got != want {
		t.Errorf("device settings table mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// Auto widths + header + emoji width (accounts/list table shape).
func TestAutoWidthsAndSpanRows(t *testing.T) {
	table := &Table{
		ColWidths: []int{11, 36, 13, 13},
		Rows: [][]Cell{
			{
				{Content: "🔑", HAlign: AlignCenter, SetHAlign: true},
				{Content: "Parity Org", ColSpan: 1},
				{Content: " Default ", HAlign: AlignCenter, SetHAlign: true},
				{Content: " Signed in ", HAlign: AlignCenter, SetHAlign: true},
			},
			{{Content: "Host"}, {Content: "localdev-community.envkey.com:2999", ColSpan: 3}},
		},
	}
	want := "" +
		"┌───────────┬────────────────────────────────────┬─────────────┬─────────────┐\n" +
		"│    🔑     │ Parity Org                         │   Default   │  Signed in  │\n" +
		"├───────────┼────────────────────────────────────┴─────────────┴─────────────┤\n" +
		"│ Host      │ localdev-community.envkey.com:2999                             │\n" +
		"└───────────┴────────────────────────────────────────────────────────────────┘"
	if got := table.String(); got != want {
		t.Errorf("accounts table mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// Auto widths from content: collaborators fixtures.
func TestAutoWidths(t *testing.T) {
	table := &Table{
		Head: []Cell{{Content: "Name"}, {Content: "Email"}, {Content: "App Role"}},
		Rows: [][]Cell{
			{{Content: "Parity Admin"}, {Content: "parity-admin@parity.local"}, {Content: "Org Owner"}},
			{{Content: "Parity Owner"}, {Content: "parity-owner@parity.local"}, {Content: "Org Owner"}},
		},
	}
	want := "" +
		"┌──────────────┬───────────────────────────┬───────────┐\n" +
		"│ Name         │ Email                     │ App Role  │\n" +
		"├──────────────┼───────────────────────────┼───────────┤\n" +
		"│ Parity Admin │ parity-admin@parity.local │ Org Owner │\n" +
		"├──────────────┼───────────────────────────┼───────────┤\n" +
		"│ Parity Owner │ parity-owner@parity.local │ Org Owner │\n" +
		"└──────────────┴───────────────────────────┴───────────┘"
	if got := table.String(); got != want {
		t.Errorf("collaborators table mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
