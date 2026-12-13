package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

const (
	completionBlockStart = "# >>> envk completion >>>"
	completionBlockEnd   = "# <<< envk completion <<<"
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
	cmd.PersistentFlags().StringVar(&shell, "shell", "", "Type of shell. If not provided, will be auto-detected")
	cmd.PersistentFlags().StringVar(&profile, "profile", "", "File path for installing autocomplete. If not provided, will be auto-detected")
	for _, action := range []string{"check", "install", "uninstall"} {
		action := action
		short := map[string]string{
			"check":     "Check whether shell tab completion is installed",
			"install":   "Install shell tab completion",
			"uninstall": "Uninstall shell tab completion",
		}[action]
		cmd.AddCommand(&cobra.Command{
			Use:   action,
			Short: short,
			Args:  cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				return a.runCompletion(action, shell, profile)
			},
		})
	}
	return cmd
}

func (a *app) runCompletion(action, shell, profile string) error {
	switch action {
	case "", "check", "install", "uninstall":
	default:
		return fmt.Errorf("Invalid action %q (choices: check, install, uninstall)", action)
	}
	if base := filepath.Base(os.Args[0]); base != "envk" && !strings.HasSuffix(base, "envkey") {
		a.line(fmt.Sprintf("Warning! Installing bash completion has unexpected behavior when the binary is not named 'envk' or 'envkey' (binary is: %s)", os.Args[0]))
	}

	shellName, err := resolveCompletionShell(shell, action == "install" || profile == "")
	if err != nil {
		return err
	}
	shellFile := profile
	if shellFile == "" {
		shellFile, err = defaultShellInitFileFor(shellName)
		if err != nil {
			return err
		}
	}

	contents, err := os.ReadFile(shellFile)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	installed := strings.Contains(string(contents), completionBlockStart) &&
		strings.Contains(string(contents), completionBlockEnd)
	a.line("Using", shellFile)

	if action == "check" {
		if installed {
			a.line("EnvKey CLI completion appears to be installed")
		} else {
			a.line("EnvKey CLI completion does NOT appear to be installed")
		}
		return a.succeed()
	}
	if action == "" {
		action = "install"
	}
	// Backup before modifying the rc file (completion.ts writes <file>.bak).
	if missing {
		if err := os.MkdirAll(filepath.Dir(shellFile), 0o755); err != nil {
			return err
		}
	}
	backup := shellFile + ".bak"
	if err := os.WriteFile(backup, contents, 0o644); err != nil {
		return err
	}
	a.line("Wrote backup shell file to", backup)

	switch action {
	case "uninstall":
		if !installed {
			a.line("EnvKey CLI completion does not appear to be installed")
			return a.succeed()
		}
		a.line("Uninstalling shell autocomplete...")
		next, ok := removeCompletionBlock(string(contents))
		if !ok {
			return errors.New("Something went wrong with autocomplete uninstall")
		}
		if err := os.WriteFile(shellFile, []byte(next), 0o644); err != nil {
			return err
		}
		if strings.Contains(next, completionBlockStart) {
			return errors.New("Something went wrong with autocomplete uninstall")
		}
		a.line("EnvKey CLI autocompletion was removed.")
		return a.succeed()
	default:
		a.line("Installing shell autocomplete...")
		script, err := a.completionScript(shellName)
		if err != nil {
			return err
		}
		block := completionBlockStart + "\n" + script
		if !strings.HasSuffix(block, "\n") {
			block += "\n"
		}
		block += completionBlockEnd + "\n"
		next := installCompletionBlock(string(contents), block)
		if missing {
			if err := os.MkdirAll(filepath.Dir(shellFile), 0o755); err != nil {
				return err
			}
		}
		if err := os.WriteFile(shellFile, []byte(next), 0o644); err != nil {
			return err
		}
		if !strings.Contains(next, completionBlockStart) {
			return errors.New("Something went wrong with autocomplete installation")
		}
		a.line("EnvKey CLI completion was installed. It will be available after starting a new shell.")
		return a.succeed()
	}
}

// completionScript generates cobra's completion script for one shell.
func (a *app) completionScript(shell string) (string, error) {
	var buf bytes.Buffer
	var err error
	switch shell {
	case "bash":
		// cobra v1.1.3 has no GenBashCompletionV2; the v1 script is the
		// equivalent generator at this version.
		err = a.root.GenBashCompletion(&buf)
	case "zsh":
		err = a.root.GenZshCompletion(&buf)
	case "fish":
		err = a.root.GenFishCompletion(&buf, true)
	default:
		return "", fmt.Errorf("Unsupported shell: %s", shell)
	}
	if err != nil {
		return "", err
	}
	return buf.String(), nil
}

// installCompletionBlock replaces the managed block when present, otherwise
// appends one.
func installCompletionBlock(contents, block string) string {
	if start, end, ok := completionBlockBounds(contents); ok {
		return contents[:start] + block + contents[end:]
	}
	trimmed := strings.TrimRight(contents, "\n")
	if trimmed != "" {
		trimmed += "\n"
	}
	return trimmed + block
}

// removeCompletionBlock drops the managed block and its markers.
func removeCompletionBlock(contents string) (string, bool) {
	start, end, ok := completionBlockBounds(contents)
	if !ok {
		return contents, false
	}
	return contents[:start] + contents[end:], true
}

// completionBlockBounds returns the byte range of the managed block including
// its trailing newline.
func completionBlockBounds(contents string) (int, int, bool) {
	start := strings.Index(contents, completionBlockStart)
	if start < 0 {
		return 0, 0, false
	}
	rest := contents[start:]
	rel := strings.Index(rest, completionBlockEnd)
	if rel < 0 {
		return 0, 0, false
	}
	end := start + rel + len(completionBlockEnd)
	if end < len(contents) && contents[end] == '\n' {
		end++
	}
	return start, end, true
}

// resolveCompletionShell validates --shell or detects the active shell. When
// the profile is explicit and no script is needed (check/uninstall), shell
// detection is skipped like the oracle's `profile || getDefaultShellInitFile()`.
func resolveCompletionShell(shell string, detect bool) (string, error) {
	if shell == "" {
		if !detect {
			return "", nil
		}
		return activeShell()
	}
	switch shell {
	case "bash", "zsh", "fish":
		return shell, nil
	default:
		return "", fmt.Errorf("Unsupported shell: %s", shell)
	}
}

// defaultShellInitFileFor is the shell rc file getDefaultShellInitFile's
// supported-shell switch resolves to.
func defaultShellInitFileFor(shell string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch shell {
	case "bash":
		return filepath.Join(home, ".bashrc"), nil
	case "zsh":
		return filepath.Join(home, ".zshrc"), nil
	case "fish":
		return filepath.Join(home, ".config", "fish", "config.fish"), nil
	default:
		return "", fmt.Errorf("Unsupported shell file for %s", shell)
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
