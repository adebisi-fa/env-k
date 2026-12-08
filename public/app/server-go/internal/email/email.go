// Package email sends the server's transactional emails (sign-up/sign-in
// verification tokens, recovery-key confirmation) over SMTP. The transport is
// configured with the same nodemailer-shaped SMTP_TRANSPORT_JSON the TS server
// reads, so operators can reuse their existing JSON.
package email

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the subset of the nodemailer transport JSON the server supports:
// {"host","port","secure","auth":{"user","pass"},"tls":{"rejectUnauthorized"}}.
type Config struct {
	Host               string
	Port               int
	User               string
	Password           string
	ImplicitTLS        bool // secure: true — SMTPS, typically port 465
	InsecureSkipVerify bool // tls.rejectUnauthorized === false
}

// parseConfig reads a nodemailer SMTP JSON object.
func parseConfig(raw string) (Config, error) {
	var j struct {
		Host   string `json:"host"`
		Port   int    `json:"port"`
		Secure *bool  `json:"secure"`
		Auth   *struct {
			User string `json:"user"`
			Pass string `json:"pass"`
		} `json:"auth"`
		TLS *struct {
			RejectUnauthorized *bool `json:"rejectUnauthorized"`
		} `json:"tls"`
	}
	if err := json.Unmarshal([]byte(raw), &j); err != nil {
		return Config{}, fmt.Errorf("SMTP_TRANSPORT_JSON: %w", err)
	}
	if j.Host == "" {
		return Config{}, errors.New("SMTP_TRANSPORT_JSON: host is required")
	}
	c := Config{Host: j.Host, Port: j.Port}
	if c.Port == 0 {
		c.Port = 587
	}
	if j.Secure != nil {
		c.ImplicitTLS = *j.Secure
	}
	if j.Auth != nil {
		c.User, c.Password = j.Auth.User, j.Auth.Pass
	}
	if j.TLS != nil && j.TLS.RejectUnauthorized != nil {
		c.InsecureSkipVerify = !*j.TLS.RejectUnauthorized
	}
	return c, nil
}

// Sender sends mail over one SMTP transport. A nil *Sender is a valid disabled
// sender: Send is a no-op, matching the TS "no transporter" dev path.
type Sender struct {
	cfg  Config
	from string // SENDER_EMAIL — the From: address
	dev  bool   // development without SMTP: log the mail instead of sending
}

// FromEnv builds the sender from SMTP_TRANSPORT_JSON, SENDER_EMAIL and
// NODE_ENV. No transport in development returns a logging sender; no transport
// in production returns nil (mail disabled) and logs a warning — the TS throws,
// but a self-hosted fork must boot without a relay and the verification-token
// flow still works via the documented DB read.
func FromEnv() (*Sender, error) {
	raw, from := os.Getenv("SMTP_TRANSPORT_JSON"), os.Getenv("SENDER_EMAIL")
	if raw == "" {
		if os.Getenv("NODE_ENV") == "development" {
			log.Println("SMTP disabled. Won't send emails in development (logging instead).")
			return &Sender{dev: true, from: from}, nil
		}
		log.Println("SMTP_TRANSPORT_JSON not set: transactional emails are disabled. " +
			"Email verification tokens must be read from the database (see docs).")
		return nil, nil
	}
	cfg, err := parseConfig(raw)
	if err != nil {
		return nil, err
	}
	if from == "" {
		return nil, errors.New("SENDER_EMAIL is required when SMTP_TRANSPORT_JSON is set")
	}
	return &Sender{cfg: cfg, from: from}, nil
}

// Send delivers one plain-text mail. Callers treat failure as non-fatal (the TS
// queues retries; here the action already committed and the client can retry).
func (s *Sender) Send(to, subject, body string) error {
	if s == nil {
		return nil
	}
	if s.dev {
		log.Printf("dev email to=%s subject=%q\n%s", to, subject, body)
		return nil
	}
	if s.cfg.User == "" {
		return errors.New("SMTP_TRANSPORT_JSON: auth.user is required")
	}
	msg := buildMessage(s.from, to, subject, body)

	addr := net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.Port))
	tlsCfg := &tls.Config{ServerName: s.cfg.Host, InsecureSkipVerify: s.cfg.InsecureSkipVerify}

	var conn net.Conn
	var err error
	if s.cfg.ImplicitTLS {
		conn, err = tls.Dial("tcp", addr, tlsCfg)
	} else {
		conn, err = net.Dial("tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp dial: %w", err)
	}
	defer conn.Close()

	sc, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		return fmt.Errorf("smtp client: %w", err)
	}
	defer sc.Quit()

	if !s.cfg.ImplicitTLS {
		if ok, _ := sc.Extension("STARTTLS"); ok {
			if err := sc.StartTLS(tlsCfg); err != nil {
				return fmt.Errorf("starttls: %w", err)
			}
		}
	}
	// PLAIN where advertised (net/smtp only sends it over TLS, which holds here:
	// implicit TLS or post-STARTTLS); relays advertising only LOGIN get the
	// fallback.
	err = sc.Auth(smtp.PlainAuth("", s.cfg.User, s.cfg.Password, s.cfg.Host))
	if err != nil && strings.Contains(err.Error(), "doesn't support PLAIN") {
		err = sc.Auth(loginAuth{user: s.cfg.User, pass: s.cfg.Password})
	}
	if err != nil {
		return fmt.Errorf("smtp auth: %w", err)
	}
	if err := sc.Mail(s.from); err != nil {
		return fmt.Errorf("mail from: %w", err)
	}
	if err := sc.Rcpt(to); err != nil {
		return fmt.Errorf("rcpt to: %w", err)
	}
	w, err := sc.Data()
	if err != nil {
		return fmt.Errorf("data: %w", err)
	}
	if _, err := w.Write([]byte(msg)); err != nil {
		return fmt.Errorf("write message: %w", err)
	}
	return w.Close()
}

// loginAuth implements SMTP AUTH LOGIN for relays that do not advertise PLAIN.
// Send only reaches it over an encrypted connection.
type loginAuth struct{ user, pass string }

func (a loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	return "LOGIN", nil, nil
}

func (a loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(string(fromServer))) {
	case "username:", "user name:", "":
		return []byte(a.user), nil
	default: // "password:" / "password"
		return []byte(a.pass), nil
	}
}

func buildMessage(from, to, subject, body string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "From: envk <%s>\r\n", from)
	fmt.Fprintf(&b, "To: %s\r\n", to)
	fmt.Fprintf(&b, "Subject: %s\r\n", subject)
	fmt.Fprintf(&b, "Date: %s\r\n", time.Now().UTC().Format(time.RFC1123Z))
	fmt.Fprintf(&b, "Message-ID: <%d@envk>\r\n", time.Now().UnixNano())
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("\r\n")
	b.WriteString(body)
	if !strings.HasSuffix(body, "\n") {
		b.WriteString("\r\n")
	}
	return b.String()
}

