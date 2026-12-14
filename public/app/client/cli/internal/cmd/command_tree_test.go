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
// generated from the TS oracle by scripts/parity/gen_command_tree.js, so a
// dropped TS command fails here instead of at release time. Aliases expand
// into full subtrees, matching yargs, which registers each alias as its own
// command (e.g. TS `people`/`users` both expose `list`).
func commandPaths() map[string]bool {
	out := map[string]bool{}
	var collect func(cmd *cobra.Command, prefixes []string)
	collect = func(cmd *cobra.Command, prefixes []string) {
		names := append([]string{cmd.Name()}, cmd.Aliases...)
		paths := make([]string, 0, len(names)*len(prefixes))
		for _, prefix := range prefixes {
			for _, name := range names {
				path := strings.TrimSpace(prefix + " " + name)
				out[path] = true
				paths = append(paths, path)
			}
		}
		for _, child := range cmd.Commands() {
			if child.Hidden || child.Name() == "help" {
				continue
			}
			collect(child, paths)
		}
	}
	app := newApp(Options{})
	for _, child := range app.root.Commands() {
		if child.Hidden || child.Name() == "help" {
			continue
		}
		collect(child, []string{"envk"})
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
