package cmd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// commandPaths is the 2.5.0 TS CLI command tree (groups, subcommands, and
// top-level aliases) the Go CLI must expose. testdata/command_tree.json is
// checked in so a dropped command fails here instead of at release time.
func commandPaths() map[string]bool {
	out := map[string]bool{}
	var collect func(cmd *cobra.Command, prefix string)
	collect = func(cmd *cobra.Command, prefix string) {
		path := strings.TrimSpace(prefix + " " + cmd.Name())
		out[path] = true
		for _, alias := range cmd.Aliases {
			out[strings.TrimSpace(prefix+" "+alias)] = true
		}
		for _, child := range cmd.Commands() {
			if child.Hidden || child.Name() == "help" {
				continue
			}
			collect(child, path)
		}
	}
	app := newApp(Options{})
	for _, child := range app.root.Commands() {
		if child.Hidden || child.Name() == "help" {
			continue
		}
		collect(child, "envk")
	}
	return out
}

func TestCommandTreeMatchesTS(t *testing.T) {
	raw, err := os.ReadFile("testdata/command_tree.json")
	if err != nil {
		t.Fatalf("read command tree fixture: %v", err)
	}
	var want []string
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatalf("parse command tree fixture: %v", err)
	}
	got := commandPaths()
	missing := []string{}
	for _, path := range want {
		if !got[path] {
			missing = append(missing, path)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("missing commands:\n  %s", strings.Join(missing, "\n  "))
	}
}
