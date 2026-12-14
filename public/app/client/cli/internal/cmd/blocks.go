package cmd

import (
	"errors"
	"fmt"
	"sort"
	"strconv"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/prompt"
	"github.com/spf13/cobra"
)

// runBlocksList implements the intended `blocks list` behavior from
// blocks_cmd/list.ts. The frozen 2.5.0 oracle crashed here (ramda default-import
// interop in the webpack bundle: `ramda_1.default` undefined reading 'sortBy');
// the TS source is fixed (named imports) and the corpus fixture re-recorded,
// so this command lists instead of reproducing the crash. Deviation from the
// original frozen recording is accepted (see docs/cli-go-port-command-review-2026-12-14.md F3).
func (a *app) runBlocksList(appArg string, connected, unconnected, all bool) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph
	conflicts := 0
	for _, b := range []bool{connected, unconnected, all} {
		if b {
			conflicts++
		}
	}
	if conflicts > 1 {
		return fmt.Errorf("Arguments connected, unconnected, and all are mutually exclusive")
	}
	var app *coreproc.Obj
	if appArg != "" {
		app = g.App(appArg)
	}
	if app == nil && !all {
		if detected := s.defaultAppArg(""); detected != "" {
			app = g.App(detected)
		}
	}
	if app == nil && !all && (connected || unconnected) {
		if len(g.Apps()) == 0 {
			a.line("Create an app before listing app blocks.")
			return a.succeed()
		}
		// TS prompts for the app when connected/unconnected is requested without one.
		if app, err = a.envsSelectApp(s, "App:"); err != nil {
			return err
		}
		if app == nil {
			return errMissingArguments
		}
	}

	listAll := app == nil || all
	var blocks []coreproc.Obj
	switch {
	case listAll:
		blocks = g.Blocks()
		if len(blocks) == 0 {
			a.line("You don't have access to any blocks.")
			return a.succeed()
		}
	case unconnected:
		connectedIDs := map[string]bool{}
		for _, b := range g.ConnectedBlocksForApp(app.ID) {
			connectedIDs[b.ID] = true
		}
		for _, b := range g.Blocks() {
			if !connectedIDs[b.ID] {
				blocks = append(blocks, b)
			}
		}
	default:
		blocks = g.ConnectedBlocksForApp(app.ID)
	}
	sort.Slice(blocks, func(i, j int) bool { return blocks[i].Name < blocks[j].Name })
	blockPlural := func(n int) string {
		if n == 1 {
			return ""
		}
		return "s"
	}

	if listAll {
		a.line(fmt.Sprintf("You have access to %d block%s:\n", len(blocks), blockPlural(len(blocks))))
		table := &clitable.Table{
			Head: []clitable.Cell{
				{Content: "Block Name"}, {Content: "Your Role"}, {Content: "Connected Apps"},
			},
			ColWidths: []int{35, 25, 35},
		}
		blockJSON := make([]cliout.Object, 0, len(blocks))
		for _, b := range blocks {
			roleName := ""
			if role := g.AppRoleForUser(b.ID, s.auth.UserID); role != nil {
				roleName = role.Name
			}
			apps := g.ConnectedAppsForBlock(b.ID)
			table.Rows = append(table.Rows, []clitable.Cell{
				{Content: b.Name}, {Content: roleName}, {Content: strconv.Itoa(len(apps))},
			})
			ids := make([]string, 0, len(apps))
			for _, app := range apps {
				ids = append(ids, app.ID)
			}
			blockJSON = append(blockJSON, cliout.Object{
				{Key: "id", Value: b.ID},
				{Key: "name", Value: b.Name},
				{Key: "apps", Value: ids},
			})
		}
		a.line(table.String())
		a.line("\nUse `envkey blocks [app]` to show the blocks connected to a specific app or `envkey blocks [app] --unconnected` to show the blocks that aren't connected.")
		return a.writeOut(cliout.Object{{Key: "blocks", Value: blockJSON}})
	}

	kind := "connected"
	if unconnected {
		kind = "unconnected"
	}
	separator := ":"
	if len(blocks) == 0 {
		separator = "."
	}
	a.line(fmt.Sprintf("%d %s block%s%s\n", len(blocks), kind, blockPlural(len(blocks)), separator))
	table := &clitable.Table{
		Head:      []clitable.Cell{{Content: "Block Name"}},
		ColWidths: []int{50},
	}
	blockJSON := make([]cliout.Object, 0, len(blocks))
	for _, b := range blocks {
		table.Rows = append(table.Rows, []clitable.Cell{{Content: b.Name}})
		blockJSON = append(blockJSON, cliout.Object{
			{Key: "id", Value: b.ID},
			{Key: "name", Value: b.Name},
		})
	}
	if len(blocks) > 0 {
		a.line(table.String())
	}
	if !unconnected {
		a.line("\nUse `envkey blocks --all` to show all permitted blocks in the org or `envkey blocks [app] --unconnected` to show only the blocks that are *not* connected.")
	}
	return a.writeOut(cliout.Object{{Key: "blocks", Value: blockJSON}})
}

func (a *app) blocksCommand() *cobra.Command {
	var connected, unconnected, all bool
	cmd := &cobra.Command{
		Use:     "blocks",
		Aliases: []string{"block"},
		Short:   "Manage reusable config blocks",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg := ""
			if len(args) > 0 {
				appArg = args[0]
			}
			return a.runBlocksList(appArg, connected, unconnected, all)
		},
	}
	listCmd := &cobra.Command{
		Use:   "list [app]",
		Short: "List permitted reusable config blocks",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			appArg := ""
			if len(args) > 0 {
				appArg = args[0]
			}
			return a.runBlocksList(appArg, connected, unconnected, all)
		},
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
	cmd.AddCommand(&cobra.Command{
		Use:   "connect [app] [block]",
		Short: "Connect a config block to an app",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			app, block := "", ""
			if len(args) > 0 {
				app = args[0]
			}
			if len(args) > 1 {
				block = args[1]
			}
			return a.runBlocksConnect(app, block)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "disconnect [app] [block]",
		Short: "Disconnect a block from an app",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			app, block := "", ""
			if len(args) > 0 {
				app = args[0]
			}
			if len(args) > 1 {
				block = args[1]
			}
			return a.runBlocksDisconnect(app, block)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "delete [name]",
		Short: "Delete a block and all its config from apps",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			return a.runBlocksDelete(name)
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

// blocksxResolveAppForPair mirrors connect/disconnect's app resolution: the
// argument, then ENVKEY detection (a block-only first positional shifts to the
// block name), then always a prompt.
func (a *app) blocksxResolveAppForPair(s *session, appArg, blockArg string) (*coreproc.Obj, string, error) {
	g := s.state.Graph
	var app *coreproc.Obj
	if appArg != "" {
		app = g.App(appArg)
	}
	blockName := blockArg
	if app == nil && s.detected != nil && s.detected.AppID != "" {
		blockOnlyArg := appArg != "" && g.FindBlock(appArg) != nil && blockArg == ""
		if appArg == "" || blockOnlyArg {
			app = g.App(s.detected.AppID)
			if app != nil {
				a.line("Detected app", app.Name, "\n")
				if blockOnlyArg {
					blockName = appArg
				}
			}
		}
	}
	if app == nil {
		selected, err := a.keysxSelect("App:", keysxAppOptions(g.Apps()), 0)
		if err != nil {
			return nil, "", err
		}
		app = g.App(selected)
	}
	if app == nil {
		return nil, "", errors.New("App not found.")
	}
	return app, blockName, nil
}

func (a *app) runBlocksConnect(appArg, blockName string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	app, blockName, err := a.blocksxResolveAppForPair(s, appArg, blockName)
	if err != nil {
		return err
	}

	blockChoices := []prompt.Option{}
	for _, block := range blocksxConnectableBlocksForApp(g, s.auth.UserID, app.ID) {
		blockChoices = append(blockChoices, prompt.Option{Value: block.ID, Label: block.Name})
	}
	if len(blockChoices) == 0 {
		return errors.New("There are no blocks available for you to connect to this app, or you don't have permission.")
	}
	if blockName == "" {
		blockName, err = a.keysxSelect("Block:", blockChoices, 0)
		if err != nil {
			return err
		}
	}

	app, block, existing, err := blocksxValidateConnectPair(g, app.Name, blockName)
	if err != nil {
		return err
	}
	if existing != nil {
		a.line("The app and block are already connected.")
		return a.succeed()
	}
	if !blocksxCanConnectBlock(g, s.auth.UserID, app.ID, block.ID) {
		return errors.New("You don't have permission to connect the app and block.")
	}

	maxOrderIndex := int64(0)
	for _, appBlock := range blocksxAppBlocks(g) {
		order := int64(0)
		if appBlock.OrderIndex != nil {
			order = *appBlock.OrderIndex
		}
		if order > maxOrderIndex {
			maxOrderIndex = order
		}
	}

	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/client/CONNECT_BLOCKS",
		Payload: []any{map[string]any{
			"appId":      app.ID,
			"blockId":    block.ID,
			"orderIndex": maxOrderIndex + 1,
		}},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Connecting the block and app failed.")
	}

	a.line("The block and app are now connected.")
	fields := cliout.Object{}
	if id := blocksxResultPayloadID(res); id != nil {
		fields = append(fields, cliout.Field{Key: "id", Value: id})
	}
	fields = append(fields,
		cliout.Field{Key: "appId", Value: app.ID},
		cliout.Field{Key: "blockId", Value: block.ID},
	)
	return a.writeOut(fields)
}

func (a *app) runBlocksDisconnect(appArg, blockName string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	app, blockName, err := a.blocksxResolveAppForPair(s, appArg, blockName)
	if err != nil {
		return err
	}

	blockChoices := []prompt.Option{}
	for _, block := range blocksxDisconnectableBlocksForApp(g, s.auth.UserID, app.ID) {
		blockChoices = append(blockChoices, prompt.Option{Value: block.ID, Label: block.Name})
	}
	if len(blockChoices) == 0 {
		return errors.New("There are no blocks that you can disconnect from this app.")
	}
	if blockName == "" {
		blockName, err = a.keysxSelect("Block:", blockChoices, 0)
		if err != nil {
			return err
		}
	}

	_, _, existing, err := blocksxValidateConnectPair(g, app.Name, blockName)
	if err != nil {
		return err
	}
	if existing == nil {
		a.line("The app and block are not connected.")
		return a.succeed()
	}
	if !blocksxCanDisconnectBlock(g, s.auth.UserID, existing.ID) {
		return errors.New("You don't have permission to connect the app and block.")
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/DISCONNECT_BLOCK",
		Payload: map[string]any{"id": existing.ID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Disconnecting the block and app failed.")
	}

	a.line("The block and app have been disconnected.")
	return a.succeed()
}

func (a *app) runBlocksDelete(nameArg string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	g := s.state.Graph

	deletable := []coreproc.Obj{}
	for _, block := range g.Blocks() {
		if blocksxCanDeleteBlock(g, s.auth.UserID, block.ID) {
			deletable = append(deletable, block)
		}
	}
	if len(deletable) == 0 {
		return errors.New("There are no blocks for which you have permission to delete.")
	}
	name := nameArg
	if name == "" {
		options := make([]prompt.Option, 0, len(deletable))
		for _, block := range deletable {
			options = append(options, prompt.Option{Value: block.ID, Label: block.Name})
		}
		sort.SliceStable(options, func(i, j int) bool { return options[i].Label < options[j].Label })
		name, err = a.keysxSelect("Block to delete:", options, 0)
		if err != nil {
			return err
		}
	}

	var block *coreproc.Obj
	for _, candidate := range g.Blocks() {
		if candidate.Name == name || candidate.ID == name {
			copy := candidate
			block = &copy
			break
		}
	}
	if block == nil {
		return errors.New("Block not found.")
	}
	if !blocksxCanDeleteBlock(g, s.auth.UserID, block.ID) {
		return errors.New("You don't have permission to delete the block.")
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/api/DELETE_BLOCK",
		Payload: map[string]any{"id": block.ID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Deleting the block failed.")
	}

	a.line(fmt.Sprintf("Block %s (%s) was deleted.", block.Name, block.ID))
	return a.writeOut(cliout.Object{})
}
