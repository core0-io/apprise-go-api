package main

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// OAuth2 SMTP (SASL XOAUTH2): the password field holds a bearer token.
// apprise-go's mailto plugin only
// speaks AUTH PLAIN, so these servers are sent to here, with net/smtp; every
// other server still goes through apprise-go.
//
// The token is used as given. Providers' access tokens usually expire (an
// hour for Google and Microsoft), so this suits a long-lived token, or one
// something else refreshes by rewriting APPRISE_SMTP_FILE.

// xoauth2 is the SASL XOAUTH2 mechanism. Like smtp.PlainAuth it refuses to
// send the token over a connection that is not encrypted, except to
// localhost.
type xoauth2 struct{ user, token string }

func (a xoauth2) Start(s *smtp.ServerInfo) (string, []byte, error) {
	if !s.TLS && !isLocalhost(s.Name) {
		return "", nil, errors.New("oauth2: refusing to send the token over an unencrypted connection")
	}
	return "XOAUTH2", []byte("user=" + a.user + "\x01auth=Bearer " + a.token + "\x01\x01"), nil
}

// Next answers a server's error challenge (a JSON status) with an empty
// line, after which the server reports the failure.
func (a xoauth2) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return []byte{}, nil
	}
	return nil, nil
}

func isLocalhost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// sendOAuth2 delivers one message to one recipient.
func sendOAuth2(c *smtpConfig, to, subject, body, format string) error {
	from, err := mail.ParseAddress(c.From)
	if err != nil {
		return fmt.Errorf("from: %w", err)
	}
	msg, err := buildMessage(from, to, subject, body, format)
	if err != nil {
		return err
	}

	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tlsConfig := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: !c.Verify} //nolint:gosec // operator's choice (verify=false)
	var conn net.Conn
	if c.Mode == "ssl" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsConfig)
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return err
	}
	_ = conn.SetDeadline(time.Now().Add(60 * time.Second))
	cl, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer cl.Close()
	if err := cl.Hello("apprise-go-api"); err != nil {
		return err
	}
	if c.Mode == "starttls" {
		if ok, _ := cl.Extension("STARTTLS"); !ok {
			return errors.New("server does not offer STARTTLS")
		}
		if err := cl.StartTLS(tlsConfig); err != nil {
			return err
		}
	}
	if err := cl.Auth(xoauth2{user: c.Username, token: c.Password}); err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	if err := cl.Mail(from.Address); err != nil {
		return err
	}
	if err := cl.Rcpt(to); err != nil {
		return err
	}
	w, err := cl.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return cl.Quit()
}

// buildMessage is a single-part message: HTML as text/html, text and
// markdown as text/plain. The subject and recipient have been validated as
// single lines, so no header can be injected through them.
func buildMessage(from *mail.Address, to, subject, body, format string) ([]byte, error) {
	ctype := "text/html"
	if format != "html" {
		ctype = "text/plain"
	}
	id := make([]byte, 12)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	domain := from.Address[strings.LastIndexByte(from.Address, '@')+1:]

	var b bytes.Buffer
	header := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	header("From", from.String())
	header("To", to)
	header("Subject", mime.QEncoding.Encode("utf-8", subject))
	header("Date", time.Now().Format(time.RFC1123Z))
	header("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	header("MIME-Version", "1.0")
	header("Content-Type", ctype+"; charset=utf-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	header("X-Mailer", "apprise-go-api")
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	if _, err := qp.Write([]byte(strings.ReplaceAll(body, "\r\n", "\n"))); err != nil {
		return nil, err
	}
	if err := qp.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
