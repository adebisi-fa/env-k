package email

import (
	"bufio"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
)

func TestParseConfig(t *testing.T) {
	c, err := parseConfig(`{"host":"smtp.example.com","port":465,"secure":true,
		"auth":{"user":"u","pass":"p"},"tls":{"rejectUnauthorized":false}}`)
	if err != nil {
		t.Fatal(err)
	}
	if c.Host != "smtp.example.com" || c.Port != 465 || !c.ImplicitTLS ||
		c.User != "u" || c.Password != "p" || !c.InsecureSkipVerify {
		t.Fatalf("parsed %+v", c)
	}
	c, err = parseConfig(`{"host":"h","auth":{"user":"u","pass":"p"}}`)
	if err != nil || c.Port != 587 || c.ImplicitTLS {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	if _, err := parseConfig(`{"port":587}`); err == nil {
		t.Fatal("missing host must error")
	}
	if _, err := parseConfig(`not json`); err == nil {
		t.Fatal("bad json must error")
	}
	if _, err := parseConfig(`{"host":"h"}`); err == nil {
		t.Fatal("missing auth must error at boot, not at first send")
	}
	if _, err := parseConfig(`{"host":"h","auth":{"pass":"p"}}`); err == nil {
		t.Fatal("missing auth.user must error at boot")
	}
}

func TestNilAndDevSenders(t *testing.T) {
	var s *Sender // disabled (production without SMTP)
	if err := s.Send("a@b.c", "sub", "body"); err != nil {
		t.Fatalf("nil sender must no-op: %v", err)
	}
	dev := &Sender{dev: true, from: "dev@example.com"}
	if err := dev.Send("a@b.c", "sub", "body"); err != nil {
		t.Fatalf("dev sender must log and succeed: %v", err)
	}
}

// stubSMTP answers one EHLO/AUTH/MAIL/RCPT/DATA/QUIT session and returns the
// received message on the channel. authScheme is what EHLO advertises.
func stubSMTP(t *testing.T, authScheme string) (string, <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	msgs := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		fmt.Fprintln(conn, "220 stub ESMTP")
		var data strings.Builder
		inData := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if inData {
				if line == "." {
					inData = false
					msgs <- data.String()
					fmt.Fprintln(conn, "250 ok")
				} else {
					data.WriteString(line + "\n")
				}
				continue
			}
			up := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(up, "EHLO"):
				fmt.Fprintf(conn, "250-stub\r\n250 AUTH %s\r\n", authScheme)
			case strings.HasPrefix(up, "AUTH PLAIN"):
				if strings.Contains(authScheme, "PLAIN") {
					fmt.Fprintln(conn, "235 ok")
				} else {
					fmt.Fprintln(conn, "504 unrecognized authentication type")
				}
			case strings.HasPrefix(up, "AUTH LOGIN"):
				if !strings.Contains(authScheme, "LOGIN") {
					fmt.Fprintln(conn, "504 unrecognized authentication type")
					break
				}
				fmt.Fprintln(conn, "334 VXNlcm5hbWU6") // "Username:"
				r.ReadString('\n')
				fmt.Fprintln(conn, "334 UGFzc3dvcmQ6") // "Password:"
				r.ReadString('\n')
				fmt.Fprintln(conn, "235 ok")
			case strings.HasPrefix(up, "MAIL"), strings.HasPrefix(up, "RCPT"),
				strings.HasPrefix(up, "RSET"):
				fmt.Fprintln(conn, "250 ok")
			case strings.HasPrefix(up, "DATA"):
				inData = true
				fmt.Fprintln(conn, "354 go")
			case strings.HasPrefix(up, "QUIT"):
				fmt.Fprintln(conn, "221 bye")
				return
			default:
				fmt.Fprintln(conn, "250 ok")
			}
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return ln.Addr().String(), msgs
}

func senderAt(t *testing.T, addr string) *Sender {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return &Sender{cfg: Config{Host: host, Port: p, User: "u", Password: "p"},
		from: "envk@example.com"}
}

func TestSendPlainAuth(t *testing.T) {
	addr, msgs := stubSMTP(t, "PLAIN")
	s := senderAt(t, addr)
	if err := s.Send("dev@envk.test", "Here's your Sign Up Token for envk", "TOKEN123"); err != nil {
		t.Fatal(err)
	}
	msg := <-msgs
	for _, want := range []string{"From: envk <envk@example.com>", "To: dev@envk.test",
		"Subject: Here's your Sign Up Token for envk", "TOKEN123"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message missing %q:\n%s", want, msg)
		}
	}
}

func TestSendLoginFallback(t *testing.T) {
	addr, msgs := stubSMTP(t, "LOGIN") // no PLAIN advertised -> loginAuth fallback
	s := senderAt(t, addr)
	if err := s.Send("dev@envk.test", "s", "body-line"); err != nil {
		t.Fatal(err)
	}
	if msg := <-msgs; !strings.Contains(msg, "body-line") {
		t.Fatalf("body missing:\n%s", msg)
	}
}

func TestSendNoUsableMechanism(t *testing.T) {
	addr, _ := stubSMTP(t, "CRAM-MD5") // neither PLAIN nor LOGIN advertised
	s := senderAt(t, addr)
	err := s.Send("dev@envk.test", "s", "body")
	if err == nil || !strings.Contains(err.Error(), "no usable auth mechanism") {
		t.Fatalf("expected mechanism error, got %v", err)
	}
}

func TestTemplates(t *testing.T) {
	sub, body := VerificationEmail("sign_up", "a@b.c", "TOK", 24)
	if !strings.Contains(sub, "Sign Up Token for envk") || !strings.Contains(body, "TOK") {
		t.Fatalf("sign_up: %q %q", sub, body)
	}
	sub, body = VerificationEmail("sign_in", "a@b.c", "TOK", 0)
	if !strings.Contains(sub, "Sign In Token") || !strings.Contains(body, "24 hours") {
		t.Fatalf("sign_in: %q %q", sub, body)
	}
	sub, body = RecoveryEmail("Ada", "Acme", "TOK")
	if !strings.Contains(sub, "Ada") || !strings.Contains(body, "Acme envk account") ||
		!strings.Contains(body, "TOK") {
		t.Fatalf("recovery: %q %q", sub, body)
	}
}

func TestInviteEmail(t *testing.T) {
	sub, body := InviteEmail("Ada Lovelace", "Acme",
		"i_abc_XYZ", "https://envk.example.com/ui/", 7*24)
	if !strings.Contains(sub, "Ada Lovelace") || !strings.Contains(sub, "Acme") {
		t.Fatalf("subject: %q", sub)
	}
	for _, want := range []string{
		"https://envk.example.com/ui/#/accept-invite",
		"i_abc_XYZ",
		"Encryption Token",
		"https://env-k.dev/download/",
		"7 days",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q:\n%s", want, body)
		}
	}
	// The link must be the deployment's UI, never upstream.
	if strings.Contains(body, "envkey.com") {
		t.Fatalf("invite body points upstream:\n%s", body)
	}
	// Defaults: no inviter name, no org, no expiry.
	sub, body = InviteEmail("", "", "i_x_Y", "https://ui.test", 0)
	if !strings.Contains(sub, "An admin") || !strings.Contains(body, "an envk organization") ||
		!strings.Contains(body, "7 days") {
		t.Fatalf("defaults: %q %q", sub, body)
	}
}

func TestDeviceGrantEmail(t *testing.T) {
	sub, body := DeviceGrantEmail("Ada", "Grace Hopper", "Acme",
		"dg_abc_XYZ", "https://envk.example.com/ui/", 24)
	if !strings.Contains(sub, "Ada") || !strings.Contains(sub, "Acme") {
		t.Fatalf("subject: %q", sub)
	}
	for _, want := range []string{
		"https://envk.example.com/ui/#/accept-invite",
		"dg_abc_XYZ",
		"Encryption Token",
		"https://env-k.dev/download/",
		"24 hours",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "envkey.com") {
		t.Fatalf("device grant body points upstream:\n%s", body)
	}
	sub, body = DeviceGrantEmail("", "", "", "dg_x_Y", "https://ui.test", 0)
	if !strings.Contains(sub, "You've been approved") ||
		!strings.Contains(body, "Hi there,") ||
		!strings.Contains(body, "an envk organization") ||
		!strings.Contains(body, "24 hours") {
		t.Fatalf("defaults: %q %q", sub, body)
	}
}

func TestFromValuesFlatOnly(t *testing.T) {
	s, err := FromValues(Values{
		HostSet: true, Host: "smtp.example.com",
		UserSet: true, User: "u",
		PasswordSet: true, Password: "p",
	}, "from@example.com", "production")
	if err != nil {
		t.Fatal(err)
	}
	if s.cfg.Host != "smtp.example.com" || s.cfg.Port != 587 ||
		s.cfg.User != "u" || s.cfg.Password != "p" ||
		s.cfg.ImplicitTLS || s.cfg.InsecureSkipVerify || s.from != "from@example.com" {
		t.Fatalf("sender %+v", s)
	}
}

func TestFromValuesFlagsOverrideJSON(t *testing.T) {
	s, err := FromValues(Values{
		TransportJSON: `{"host":"jsonhost","port":465,"secure":true,"auth":{"user":"jsonuser","pass":"jsonpass"},"tls":{"rejectUnauthorized":false}}`,
		HostSet:       true, Host: "flaghost",
		PortSet: true, Port: 587,
		SecureSet: true, Secure: false,
		UserSet: true, User: "flaguser",
		RejectUnauthorizedSet: true, RejectUnauthorized: true,
	}, "from@example.com", "production")
	if err != nil {
		t.Fatal(err)
	}
	if s.cfg.Host != "flaghost" || s.cfg.Port != 587 || s.cfg.ImplicitTLS ||
		s.cfg.User != "flaguser" || s.cfg.Password != "jsonpass" ||
		s.cfg.InsecureSkipVerify {
		t.Fatalf("sender %+v", s)
	}
}

func TestFromValuesRequires(t *testing.T) {
	if _, err := FromValues(Values{HostSet: true, Host: "h"}, "from@example.com", "production"); err == nil {
		t.Fatal("missing auth.user must fail")
	}
	if _, err := FromValues(Values{HostSet: true, Host: "h", UserSet: true, User: "u"}, "", "production"); err == nil {
		t.Fatal("missing sender must fail")
	}
}

func TestFromValuesDisabled(t *testing.T) {
	s, err := FromValues(Values{}, "", "production")
	if err != nil || s != nil {
		t.Fatalf("production without SMTP = %v, %v; want nil, nil", s, err)
	}
	d, err := FromValues(Values{}, "", "development")
	if err != nil || d == nil || !d.dev {
		t.Fatalf("development without SMTP = %+v, %v", d, err)
	}
}
