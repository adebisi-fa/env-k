package prompt

import (
	"errors"
	"strings"
	"testing"
)

func TestText(t *testing.T) {
	p := New(strings.NewReader("hello\n\n"), &strings.Builder{})
	if got, err := p.Text("Name:", ""); err != nil || got != "hello" {
		t.Fatalf("Text = %q, %v", got, err)
	}
	if got, err := p.Text("Name:", "default"); err != nil || got != "default" {
		t.Fatalf("Text default = %q, %v", got, err)
	}
}

func TestTextEOF(t *testing.T) {
	p := New(strings.NewReader(""), &strings.Builder{})
	if _, err := p.Text("Name:", ""); !errors.Is(err, ErrClosed) {
		t.Fatalf("Text EOF err = %v, want ErrClosed", err)
	}
}

func TestPassword(t *testing.T) {
	p := New(strings.NewReader("s3cret\n"), &strings.Builder{})
	if got, err := p.Password("Passphrase:"); err != nil || got != "s3cret" {
		t.Fatalf("Password = %q, %v", got, err)
	}
}

func TestConfirm(t *testing.T) {
	p := New(strings.NewReader("maybe\ny\n\n"), &strings.Builder{})
	if got, err := p.Confirm("Sure?", false); err != nil || !got {
		t.Fatalf("Confirm = %v, %v", got, err)
	}
	if got, err := p.Confirm("Sure?", true); err != nil || !got {
		t.Fatalf("Confirm default = %v, %v", got, err)
	}
}

func TestSelect(t *testing.T) {
	options := []Option{{Value: "a", Label: "Apple"}, {Value: "b", Label: "Banana"}}
	p := New(strings.NewReader("0\n2\n"), &strings.Builder{})
	if got, err := p.Select("Pick:", options, 0); err != nil || got != "b" {
		t.Fatalf("Select = %q, %v", got, err)
	}
	p = New(strings.NewReader(""), &strings.Builder{})
	if _, err := p.Select("Pick:", options, 0); !errors.Is(err, ErrClosed) {
		t.Fatalf("Select EOF err = %v, want ErrClosed", err)
	}
}
