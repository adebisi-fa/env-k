package cmd

import (
	"io"
	"net/http"
	"time"

	"github.com/spf13/cobra"
)

func (a *app) coreCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "core",
		Short: "Commands to manage the EnvKey core process",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Get EnvKey core process status",
		RunE:  func(*cobra.Command, []string) error { return a.runCoreStatus() },
	})
	return cmd
}

func (a *app) runCoreStatus() error {
	if coreProcessAlive() {
		a.line("EnvKey core process is running.")
	} else {
		a.line("EnvKey core process is not running.")
	}
	return a.succeed()
}

// coreProcessAlive mirrors core_proc isAlive: the status port first, then the
// main port. Both /alive routes are unauthenticated.
func coreProcessAlive() bool {
	client := &http.Client{Timeout: 2 * time.Second}
	for _, port := range []string{"19049", "19047"} {
		res, err := client.Get("http://localhost:" + port + "/alive")
		if err != nil {
			continue
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode == http.StatusOK {
			return true
		}
	}
	return false
}
