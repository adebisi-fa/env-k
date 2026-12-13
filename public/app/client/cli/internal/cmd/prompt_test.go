package cmd

import (
	"strings"
	"testing"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/prompt"
)

type scriptedPrompter struct{ answers []string }

func (s *scriptedPrompter) next() string {
	if len(s.answers) == 0 {
		return ""
	}
	answer := s.answers[0]
	s.answers = s.answers[1:]
	return answer
}

func (s *scriptedPrompter) Text(_, initial string) (string, error) {
	if answer := s.next(); answer != "" {
		return answer, nil
	}
	return initial, nil
}

func (s *scriptedPrompter) Password(string) (string, error) { return s.next(), nil }

func (s *scriptedPrompter) Confirm(string, bool) (bool, error) { return s.next() == "y", nil }

func (s *scriptedPrompter) Select(string, []prompt.Option, int) (string, error) {
	return s.next(), nil
}

func TestPrompterAutoModeRefuses(t *testing.T) {
	a := &app{opts: Options{Prompt: &scriptedPrompter{answers: []string{"x"}}}}
	a.mode = cliout.New(&strings.Builder{}, true, false, "")
	if _, err := a.prompter(); err != errMissingArguments {
		t.Fatalf("auto prompter err = %v, want errMissingArguments", err)
	}
}

func TestPrompterNonTerminalRefuses(t *testing.T) {
	a := &app{opts: Options{In: strings.NewReader(""), Out: &strings.Builder{}, Err: &strings.Builder{}}}
	a.mode = cliout.New(&strings.Builder{}, false, false, "")
	if _, err := a.prompter(); err != errMissingArguments {
		t.Fatalf("non-terminal prompter err = %v, want errMissingArguments", err)
	}
}

func TestPrompterInjected(t *testing.T) {
	want := &scriptedPrompter{answers: []string{"y"}}
	a := &app{opts: Options{Prompt: want}}
	a.mode = cliout.New(&strings.Builder{}, false, false, "")
	got, err := a.prompter()
	if err != nil {
		t.Fatalf("prompter err = %v", err)
	}
	if got != want {
		t.Fatalf("prompter = %v, want injected", got)
	}
}
