// Package prompt provides the minimal terminal prompts the TS CLI got from
// enquirer: text, password, confirm, and single select.
package prompt

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/term"
)

// ErrClosed is returned when the input stream ends before a value is read.
var ErrClosed = errors.New("input closed")

// Option is one single-select choice.
type Option struct {
	Value string
	Label string
}

// Prompter reads answers from In and writes questions to Out.
type Prompter struct {
	In  io.Reader
	Out io.Writer
	buf *bufio.Reader
}

// New returns a Prompter for the given streams.
func New(in io.Reader, out io.Writer) *Prompter {
	return &Prompter{In: in, Out: out}
}

func (p *Prompter) reader() *bufio.Reader {
	if p.buf == nil {
		p.buf = bufio.NewReader(p.In)
	}
	return p.buf
}

func (p *Prompter) ask(label string) (string, error) {
	if _, err := fmt.Fprint(p.Out, label+" "); err != nil {
		return "", err
	}
	line, err := p.reader().ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		if errors.Is(err, io.EOF) {
			return "", ErrClosed
		}
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// Text reads one line, using initial when the answer is empty.
func (p *Prompter) Text(label, initial string) (string, error) {
	answer, err := p.ask(label)
	if err != nil {
		return "", err
	}
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return initial, nil
	}
	return answer, nil
}

// Password reads a line without echoing when In is the process terminal.
func (p *Prompter) Password(label string) (string, error) {
	fmt.Fprint(p.Out, label+" ")
	if f, ok := p.In.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		raw, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(p.Out)
		if err != nil {
			return "", err
		}
		return string(raw), nil
	}
	answer, err := p.reader().ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && answer != "") {
		if errors.Is(err, io.EOF) {
			return "", ErrClosed
		}
		return "", err
	}
	return strings.TrimRight(answer, "\r\n"), nil
}

// Confirm asks a yes/no question; an empty answer keeps def.
func (p *Prompter) Confirm(label string, def bool) (bool, error) {
	hint := "y/N"
	if def {
		hint = "Y/n"
	}
	for {
		answer, err := p.ask(label + " (" + hint + ")")
		if err != nil {
			return false, err
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "":
			return def, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		fmt.Fprintln(p.Out, "Please answer yes or no.")
	}
}

// Select prints numbered options and returns the chosen Value. An answer may
// be a number or the option's value/label.
func (p *Prompter) Select(label string, options []Option, initial int) (string, error) {
	if len(options) == 0 {
		return "", errors.New("no choices available")
	}
	fmt.Fprintln(p.Out, label)
	for i, opt := range options {
		marker := " "
		if i == initial {
			marker = ">"
		}
		fmt.Fprintf(p.Out, " %s %d) %s\n", marker, i+1, opt.Label)
	}
	for {
		answer, err := p.ask("Enter a number:")
		if err != nil {
			return "", err
		}
		answer = strings.TrimSpace(answer)
		if answer == "" {
			return options[initial].Value, nil
		}
		if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(options) {
			return options[n-1].Value, nil
		}
		for _, opt := range options {
			if strings.EqualFold(answer, opt.Value) || strings.EqualFold(answer, opt.Label) {
				return opt.Value, nil
			}
		}
		fmt.Fprintln(p.Out, "Please enter one of the listed numbers.")
	}
}
