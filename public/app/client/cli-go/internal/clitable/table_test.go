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

// Word-wrap tokens and wrapping widths: rbac descriptions at 48, headers at 8.
func TestWordWrap(t *testing.T) {
	description := "Can view and update all environments. Can manage servers, manage users, manage CLI keys, and update app settings. Can connect and disconnect blocks. Can read app logs."
	want := []string{
		"Can view and update all environments. Can manage",
		"servers, manage users, manage CLI keys, and",
		"update app settings. Can connect and disconnect",
		"blocks. Can read app logs.",
	}
	if got := wordWrap(48, description); !equalStrings(got, want) {
		t.Fatalf("wordWrap = %#v\nwant       %#v", got, want)
	}
	if got := wordWrap(8, "Allows CLI Keys"); !equalStrings(got, []string{"Allows", "CLI Keys"}) {
		t.Fatalf("header wrap = %#v", got)
	}
}

// Fixed-width word wrap plus centered vertical alignment: rbac/app-roles row.
func TestWordWrapAndVAlign(t *testing.T) {
	table := &Table{
		ColWidths: []int{11, 50, 18},
		WordWrap:  true,
		Head: []Cell{
			{Content: "Name"}, {Content: "Description"}, {Content: "Default All Apps"},
		},
		Rows: [][]Cell{{
			{Content: "Admin", VAlign: VAlignCenter, SetVAlign: true},
			{Content: "Can view and update all environments. Can manage servers, manage users, manage CLI keys, and update app settings. Can connect and disconnect blocks. Can read app logs."},
			{Content: "Yes", HAlign: AlignCenter, SetHAlign: true, VAlign: VAlignCenter, SetVAlign: true},
		}},
	}
	want := "" +
		"┌───────────┬──────────────────────────────────────────────────┬──────────────────┐\n" +
		"│ Name      │ Description                                      │ Default All Apps │\n" +
		"├───────────┼──────────────────────────────────────────────────┼──────────────────┤\n" +
		"│           │ Can view and update all environments. Can manage │                  │\n" +
		"│           │ servers, manage users, manage CLI keys, and      │                  │\n" +
		"│ Admin     │ update app settings. Can connect and disconnect  │       Yes        │\n" +
		"│           │ blocks. Can read app logs.                       │                  │\n" +
		"└───────────┴──────────────────────────────────────────────────┴──────────────────┘"
	if got := table.String(); got != want {
		t.Errorf("app role table mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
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

// RowSpan: the versions list table shape (scripts/parity/fixtures/versions/
// list). cli-table3 renders the lower row's top border from the spanning
// cell's next content line, which is why the Date line and the border share a
// row. Expected output generated with cli-table3@0.6.0 (ANSI stripped).
func TestRowSpanChangesetTable(t *testing.T) {
	table := &Table{
		Head: []Cell{{Content: "Changeset"}, {Content: "Version Num"}, {Content: "Keys Affected"}},
		Rows: [][]Cell{
			{
				{Content: "Commit: #1\nAuthor: Parity Owner <parity-owner@parity.local>\nDate:   2026-12-07T00:00:00.000Z \n\nparity seed commit", RowSpan: 2},
				{Content: "v1"},
				{Content: "PARITY_KEY1 PARITY_KEY2"},
			},
			{{Content: "v2"}, {Content: "PARITY_KEY3"}},
			{
				{Content: "Commit: #2\nAuthor: Parity Admin <parity-admin@parity.local>\nDate:   2026-12-07T00:05:00.000Z "},
				{Content: "v3"},
				{Content: "PARITY_NEW_KEY"},
			},
		},
	}
	want := "" +
		"┌──────────────────────────────────────────────────┬─────────────┬─────────────────────────┐\n" +
		"│ Changeset                                        │ Version Num │ Keys Affected           │\n" +
		"├──────────────────────────────────────────────────┼─────────────┼─────────────────────────┤\n" +
		"│ Commit: #1                                       │ v1          │ PARITY_KEY1 PARITY_KEY2 │\n" +
		"│ Author: Parity Owner <parity-owner@parity.local> │             │                         │\n" +
		"│ Date:   2026-12-07T00:00:00.000Z                 ├─────────────┼─────────────────────────┤\n" +
		"│                                                  │ v2          │ PARITY_KEY3             │\n" +
		"│ parity seed commit                               │             │                         │\n" +
		"├──────────────────────────────────────────────────┼─────────────┼─────────────────────────┤\n" +
		"│ Commit: #2                                       │ v3          │ PARITY_NEW_KEY          │\n" +
		"│ Author: Parity Admin <parity-admin@parity.local> │             │                         │\n" +
		"│ Date:   2026-12-07T00:05:00.000Z                 │             │                         │\n" +
		"└──────────────────────────────────────────────────┴─────────────┴─────────────────────────┘"
	if got := table.String(); got != want {
		t.Errorf("versions table mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
