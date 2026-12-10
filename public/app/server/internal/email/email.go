// Package email sends the server's transactional emails (sign-up/sign-in
// verification tokens, recovery-key confirmation) over SMTP. The transport is
// configured with the same nodemailer-shaped SMTP_TRANSPORT_JSON the TS server
// reads, so operators can reuse their existing JSON.
package email

import (
	"crypto/tls"
	"encoding/base64"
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
	if j.Auth == nil || j.Auth.User == "" {
		return Config{}, errors.New("SMTP_TRANSPORT_JSON: auth.user is required")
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

// Values is the SMTP surface: the env JSON plus the flat CLI overrides. The
// env form stays SMTP_TRANSPORT_JSON (one line); the CLI flattens the same
// fields into -smtp-* flags.
type Values struct {
	TransportJSON string
	Host          string
	Port          int
	Secure        bool
	User          string
	Password      string
	// RejectUnauthorized maps to the JSON tls.rejectUnauthorized (true means
	// verify the certificate; false accepts self-signed relays).
	RejectUnauthorized bool

	HostSet               bool
	PortSet               bool
	SecureSet             bool
	UserSet               bool
	PasswordSet           bool
	RejectUnauthorizedSet bool
}

// FromEnv builds the sender from SMTP_TRANSPORT_JSON, SENDER_EMAIL and
// NODE_ENV.
func FromEnv() (*Sender, error) {
	return FromValues(Values{TransportJSON: os.Getenv("SMTP_TRANSPORT_JSON")},
		os.Getenv("SENDER_EMAIL"), os.Getenv("NODE_ENV"))
}

// FromValues builds the sender from the env JSON plus flat CLI flags. Explicit
// flag fields override the corresponding JSON fields; unset fields inherit the
// JSON. No transport in development returns a logging sender; no transport in
// production returns nil (mail disabled) and logs a warning — the TS throws,
// but a self-hosted fork must boot without a relay and the verification-token
// flow still works via the documented DB read.
func FromValues(v Values, senderEmail, nodeEnv string) (*Sender, error) {
	raw := strings.TrimSpace(v.TransportJSON)
	// empty string counts as unset: compose passes ${VAR:-} defaults through.
	var cfg Config
	enabled := false
	if raw != "" {
		c, err := parseConfig(raw)
		if err != nil {
			return nil, err
		}
		cfg, enabled = c, true
	}
	// An explicit flat flag also enables SMTP when the env JSON is absent.
	if v.HostSet {
		cfg.Host, enabled = v.Host, true
	}
	if v.PortSet {
		cfg.Port, enabled = v.Port, true
	}
	if v.SecureSet {
		cfg.ImplicitTLS, enabled = v.Secure, true
	}
	if v.UserSet {
		cfg.User, enabled = v.User, true
	}
	if v.PasswordSet {
		cfg.Password, enabled = v.Password, true
	}
	if v.RejectUnauthorizedSet {
		cfg.InsecureSkipVerify, enabled = !v.RejectUnauthorized, true
	}

	if !enabled {
		if nodeEnv == "development" {
			log.Println("SMTP disabled. Won't send emails in development (logging instead).")
			return &Sender{dev: true, from: senderEmail}, nil
		}
		log.Println("SMTP_TRANSPORT_JSON not set: transactional emails are disabled. " +
			"Email verification tokens must be read from the database (see docs).")
		return nil, nil
	}
	if cfg.Port == 0 {
		cfg.Port = 587
	}
	if cfg.Host == "" {
		return nil, errors.New("SMTP: host is required")
	}
	if cfg.User == "" {
		return nil, errors.New("SMTP: auth.user is required")
	}
	if senderEmail == "" {
		return nil, errors.New("SENDER_EMAIL is required when SMTP is configured")
	}
	return &Sender{cfg: cfg, from: senderEmail}, nil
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

	// Post-commit callers run after the response; a hung relay must never hang
	// the process, so the whole exchange runs under one deadline.
	dialer := net.Dialer{Timeout: 10 * time.Second}
	var conn net.Conn
	var err error
	if s.cfg.ImplicitTLS {
		conn, err = tls.DialWithDialer(&dialer, "tcp", addr, tlsCfg)
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp dial: %w", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))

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
	// Pick the mechanism from what the server advertises: net/smtp's Client.Auth
	// sends whatever it is given regardless of advertisement, so a string-match
	// on a "doesn't support PLAIN" error would never fire. PLAIN is preferred;
	// LOGIN covers the relays that advertise only that.
	auth := smtp.Auth(smtp.PlainAuth("", s.cfg.User, s.cfg.Password, s.cfg.Host))
	if ok, mechs := sc.Extension("AUTH"); ok && !strings.Contains(strings.ToUpper(mechs), "PLAIN") {
		if !strings.Contains(strings.ToUpper(mechs), "LOGIN") {
			return fmt.Errorf("smtp relay advertises no usable auth mechanism: %q", mechs)
		}
		auth = loginAuth{user: s.cfg.User, pass: s.cfg.Password}
	}
	if err := sc.Auth(auth); err != nil {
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
	// The server's prompts are base64-encoded ("Username:" / "Password:");
	// anything unrecognized must not receive the password.
	challenge := ""
	if len(fromServer) > 0 {
		decoded, err := base64.StdEncoding.DecodeString(string(fromServer))
		if err != nil {
			decoded = fromServer // tolerate plaintext prompts
		}
		challenge = strings.ToLower(strings.TrimSpace(string(decoded)))
	}
	switch {
	case challenge == "" || strings.HasPrefix(challenge, "user"):
		return []byte(a.user), nil
	case strings.HasPrefix(challenge, "pass"):
		return []byte(a.pass), nil
	}
	return nil, fmt.Errorf("smtp LOGIN: unexpected server challenge %q", challenge)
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
