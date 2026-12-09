package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

const (
	completionPlaceholderStart = "###-begin-envkey-completions-###"
	completionPlaceholderEnd   = "###-end-envkey-completions-###"
)

func (a *app) completionCommand() *cobra.Command {
	var shell, profile string
	cmd := &cobra.Command{
		Use:   "completion [action]",
		Short: "Install or uninstall shell tab completion",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			action := ""
			if len(args) > 0 {
				action = args[0]
			}
			return a.runCompletion(action, shell, profile)
		},
	}
	cmd.Flags().StringVar(&shell, "shell", "", "Type of shell. If not provided, will be auto-detected")
	cmd.Flags().StringVar(&profile, "profile", "", "File path for installing autocomplete. If not provided, will be auto-detected")
	return cmd
}

func (a *app) runCompletion(action, shell, profile string) error {
	switch action {
	case "", "check", "install", "uninstall":
	default:
		return fmt.Errorf("Invalid action %q (choices: check, install, uninstall)", action)
	}
	if !strings.HasSuffix(os.Args[0], "envkey") {
		a.line(fmt.Sprintf("Warning! Installing bash completion has unexpected behavior when the binary is not named 'envkey' (binary is: %s)", os.Args[0]))
	}
	shellFile := profile
	if shellFile == "" {
		var err error
		shellFile, err = defaultShellInitFile(shell)
		if err != nil {
			return err
		}
	}
	contents, err := os.ReadFile(shellFile)
	if err != nil {
		return err
	}
	installed := strings.Contains(string(contents), completionPlaceholderStart) &&
		strings.Contains(string(contents), completionPlaceholderEnd)
	a.line("Using", shellFile)

	if action == "check" {
		if installed {
			a.line("EnvKey CLI completion appears to be installed")
		} else {
			a.line("EnvKey CLI completion does NOT appear to be installed")
		}
		return a.succeed()
	}

	// install/uninstall rewrite shell rc files with yargs' generated completion
	// script, which the Go build does not embed. The action is not part of the
	// parity corpus; the check path above is.
	if action == "" {
		action = "install"
	}
	return fmt.Errorf("completion %s is not supported in this build (port pending)", action)
}

func defaultShellInitFile(shell string) (string, error) {
	if shell == "" {
		detected, err := activeShell()
		if err != nil {
			return "", err
		}
		shell = detected
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch shell {
	case "bash":
		for _, name := range []string{".profile", ".bash_profile", ".bashrc"} {
			p := filepath.Join(home, name)
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
		return "", errors.New("No bash profile found")
	case "zsh":
		return filepath.Join(home, ".zshrc"), nil
	case "fish":
		return filepath.Join(home, ".config", "fish", "config.fish"), nil
	default:
		detected, err := activeShell()
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("Unsupported shell file for %s", detected)
	}
}

func activeShell() (string, error) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		return "", errors.New("Shell could not be detected. Try re-running with --profile option")
	}
	for _, known := range []string{"bash", "zsh", "fish"} {
		if strings.Contains(shell, known) {
			return known, nil
		}
	}
	return "", fmt.Errorf("Unsupported shell: %s", shell)
}
