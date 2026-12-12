package cmd

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

func (a *app) archivesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "archives",
		Aliases: []string{"archive"},
		Short:   "Export and import org archives",
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.demandSubcommand(cmd) },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "export [dir]",
		Short: "Export an encrypted org archive",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			dir := "."
			if len(args) > 0 {
				dir = args[0]
			}
			return a.runArchiveExport(dir)
		},
	})
	return cmd
}

func (a *app) runArchiveExport(dir string) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}
	org := s.state.Graph.Org()
	if org == nil {
		return fmt.Errorf("organization not found in state")
	}
	if !s.state.Graph.HasOrgPermission(s.auth.UserID, "org_archive_import_export") {
		return fmt.Errorf("You don't have permission to export an archive for %s.", org.Name)
	}

	fileName := strings.ToLower(strings.ReplaceAll(org.Name, " ", "-")) + "-" +
		time.Now().UTC().Format("2006-01-02") + ".envkey-archive"
	filePath, err := filepath.Abs(filepath.Join(dir, fileName))
	if err != nil {
		return err
	}

	a.spinnerStart("Exporting org archive...")

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/EXPORT_ORG",
		Payload: map[string]any{"filePath": filePath},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "There was a problem exporting the org archive.")
	}
	var payload struct {
		EncryptionKey string `json:"encryptionKey"`
	}
	if len(res.ResultAction) > 0 {
		var action struct {
			Payload json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(res.ResultAction, &action) == nil {
			_ = json.Unmarshal(action.Payload, &payload)
		}
	}

	a.line("Org archive exported to:")
	a.line(filePath)
	a.line("Encryption Key:")
	a.line(payload.EncryptionKey)
	if err := a.writeOut(cliout.Object{
		{Key: "filePath", Value: filePath},
		{Key: "encryptionKey", Value: payload.EncryptionKey},
	}); err != nil {
		return err
	}
	return nil
}
