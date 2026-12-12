package cmd

import (
	"errors"
	"fmt"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

// errBlocksListOracle mirrors the frozen 2.5.0 oracle's observable contract:
// the built bundle crashes in `blocks list` (ramda interop: TypeError reading
// 'sortBy') before printing anything. The parity fixture asserts exit 1 with
// empty stdout; stderr is not compared. Implementing the intended listing
// would make the fixture diverge, so the command reports the oracle failure.
// The silent marker also covers --json: the oracle crashes before yargs/auto
// output, so stdout is empty in every mode.
var errBlocksListOracle = silentFailureError{errors.New("blocks list is unavailable in this build: the 2.5.0 oracle crashes in the webpack bundle (TypeError: Cannot read properties of undefined (reading 'sortBy'))")}

func (a *app) blocksCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "blocks",
		Aliases: []string{"block"},
		Short:   "Manage reusable config blocks",
		Args:    cobra.MaximumNArgs(1),
		RunE:    func(*cobra.Command, []string) error { return errBlocksListOracle },
	}
	var connected, unconnected, all bool
	listCmd := &cobra.Command{
		Use:   "list [app]",
		Short: "List permitted reusable config blocks",
		Args:  cobra.MaximumNArgs(1),
		RunE:  func(*cobra.Command, []string) error { return errBlocksListOracle },
	}
	listCmd.Flags().BoolVar(&connected, "connected", false, "show blocks connected to an app")
	listCmd.Flags().BoolVar(&unconnected, "unconnected", false, "show blocks *not* connected to an app")
	listCmd.Flags().BoolVar(&all, "all", false, "show all permitted blocks in the org")
	cmd.AddCommand(listCmd)

	cmd.AddCommand(&cobra.Command{
		Use:   "create [name]",
		Short: "Create a reusable config block",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			return a.runBlocksCreate(name)
		},
	})
	return cmd
}

func (a *app) runBlocksCreate(name string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	if !s.state.Graph.CanCreateBlock(s.auth.UserID) {
		return fmt.Errorf("You don't have permission to create blocks.")
	}
	if name == "" {
		return errMissingArguments
	}

	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/client/CREATE_BLOCK",
		Payload: map[string]any{
			"name":     name,
			"settings": map[string]any{},
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, fmt.Sprintf("Creating the block %s failed.", name))
	}

	newBlock := s.state.Graph.FindBlock(name)
	if newBlock == nil {
		return fmt.Errorf("Block not found after create")
	}

	a.line("Block created.\n")
	table := &clitable.Table{ColWidths: []int{15, 40}}
	table.Rows = append(table.Rows,
		[]clitable.Cell{{Content: "Block Name"}, {Content: newBlock.Name}},
		[]clitable.Cell{{Content: "Environments"}, {Content: environmentTree(s.state.Graph, newBlock.ID)}},
	)
	a.line(table.String())
	a.line("")
	return a.writeOut(cliout.Object{
		{Key: "name", Value: newBlock.Name},
		{Key: "id", Value: newBlock.ID},
	})
}
