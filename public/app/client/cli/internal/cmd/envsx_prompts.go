package cmd

// Selection prompts ported from cli-ts/src/lib/args.ts (getAppChoices,
// getAppAndBlockChoices, getEnvironmentChoices). Every selector routes through
// a.prompter(), which returns errMissingArguments in auto mode — the same
// silent exit TS produces when its disabled prompt throws.

import (
	"sort"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/prompt"
)

// envsAppAndBlockOptions lists apps as "App: name" and blocks as
// "Block: name", sorted by label, mirroring getAppAndBlockChoices.
func envsAppAndBlockOptions(g coreproc.Graph) []prompt.Option {
	var opts []prompt.Option
	for _, app := range g.Apps() {
		opts = append(opts, prompt.Option{Value: app.ID, Label: "App: " + app.Name})
	}
	for _, block := range g.Blocks() {
		opts = append(opts, prompt.Option{Value: block.ID, Label: "Block: " + block.Name})
	}
	sort.Slice(opts, func(i, j int) bool { return opts[i].Label < opts[j].Label })
	return opts
}

// envsAppOptions lists apps by name, mirroring getAppChoices.
func envsAppOptions(g coreproc.Graph) []prompt.Option {
	var opts []prompt.Option
	for _, app := range g.Apps() {
		opts = append(opts, prompt.Option{Value: app.ID, Label: app.Name})
	}
	sort.Slice(opts, func(i, j int) bool { return opts[i].Label < opts[j].Label })
	return opts
}

// envsEnvironmentOptions lists an env parent's environments: parents with
// their branch subs indented, or parents only when includeSubs is false,
// mirroring getEnvironmentChoices.
func envsEnvironmentOptions(g coreproc.Graph, envParentID string, includeSubs bool) []prompt.Option {
	var opts []prompt.Option
	for _, env := range g.EnvironmentsByEnvParentID()[envParentID] {
		if env.IsSub {
			continue
		}
		opts = append(opts, prompt.Option{Value: env.ID, Label: g.EnvName(env.ID)})
		if !includeSubs {
			continue
		}
		for _, sub := range g.SubEnvironmentsByParentID()[env.ID] {
			opts = append(opts, prompt.Option{Value: sub.ID, Label: "  " + sub.SubName})
		}
	}
	return opts
}

// envsSelectAppOrBlock prompts until an app or block resolves.
func (a *app) envsSelectAppOrBlock(s *session, label string) (*coreproc.Obj, error) {
	p, err := a.prompter()
	if err != nil {
		return nil, err
	}
	opts := envsAppAndBlockOptions(s.state.Graph)
	if len(opts) == 0 {
		return nil, errMissingArguments
	}
	id, err := p.Select(label, opts, 0)
	if err != nil {
		return nil, err
	}
	return lookupEnvParent(s.state.Graph, id), nil
}

// envsSelectApp prompts until an app resolves.
func (a *app) envsSelectApp(s *session, label string) (*coreproc.Obj, error) {
	p, err := a.prompter()
	if err != nil {
		return nil, err
	}
	opts := envsAppOptions(s.state.Graph)
	if len(opts) == 0 {
		return nil, errMissingArguments
	}
	id, err := p.Select(label, opts, 0)
	if err != nil {
		return nil, err
	}
	return s.state.Graph.App(id), nil
}

// envsSelectEnvironment prompts until an environment of envParentID resolves.
func (a *app) envsSelectEnvironment(s *session, envParentID, label string, includeSubs bool) (*coreproc.Obj, error) {
	p, err := a.prompter()
	if err != nil {
		return nil, err
	}
	opts := envsEnvironmentOptions(s.state.Graph, envParentID, includeSubs)
	if len(opts) == 0 {
		return nil, errMissingArguments
	}
	id, err := p.Select(label, opts, 0)
	if err != nil {
		return nil, err
	}
	if env, ok := s.state.Graph[id]; ok {
		copy := env
		return &copy, nil
	}
	return nil, errMissingArguments
}

// envsPromptNumber asks for a positive integer (version / commit / minutes),
// mirroring the TS numeral and version-number input prompts.
func (a *app) envsPromptNumber(label string) (int, error) {
	p, err := a.prompter()
	if err != nil {
		return 0, err
	}
	answer, err := p.Text(label, "")
	if err != nil {
		return 0, err
	}
	n, ok := parseVersionNumber(answer)
	if !ok || n < 1 {
		return 0, errMissingArguments
	}
	return n, nil
}
