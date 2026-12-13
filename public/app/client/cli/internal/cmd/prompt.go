package cmd

import (
	"os"

	"github.com/envkey/envkey/public/app/client/cli/internal/prompt"
	"golang.org/x/term"
)

// Prompter is the terminal prompt surface commands use. It matches
// *prompt.Prompter; tests inject scripted implementations.
type Prompter interface {
	Text(label, initial string) (string, error)
	Password(label string) (string, error)
	Confirm(label string, def bool) (bool, error)
	Select(label string, options []prompt.Option, initial int) (string, error)
}

// prompter returns the prompt implementation, or errMissingArguments when
// prompting is disabled or unavailable. Auto mode never reads stdin; a
// non-terminal stdin keeps the port's non-interactive behavior.
func (a *app) prompter() (Prompter, error) {
	if a.auto() {
		return nil, errMissingArguments
	}
	if a.opts.Prompt != nil {
		return a.opts.Prompt, nil
	}
	in := a.opts.In
	if in == nil {
		in = os.Stdin
	}
	if f, ok := in.(*os.File); !ok || !term.IsTerminal(int(f.Fd())) {
		return nil, errMissingArguments
	}
	return prompt.New(in, a.err), nil
}
