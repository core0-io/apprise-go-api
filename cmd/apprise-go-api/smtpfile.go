package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
)

// The SMTP server can come from a file instead of APPRISE_SMTP_*, so it can
// change without a restart: APPRISE_SMTP_FILE is read at startup and again on
// SIGHUP. Whatever writes the file -- an operator, a mounted secret, an
// orchestrator's template -- owns the setting; this service only reads it.
//
// The file is one JSON object:
//
//	{"host": "smtp.example.com", "port": 587, "username": "relay",
//	 "password": "…", "from": "Alerts <alerts@example.com>",
//	 "mode": "starttls", "verify": true, "auth": "plain"}
//
// port and verify may also be strings ("587", "false"), which is what a
// template rendering every field the same way produces. An object without a
// host, or a missing file, means no server. A reload that fails keeps the
// server already loaded.

// smtpFile is the file's object: every field optional, port and verify as
// either type.
type smtpFile struct {
	Host     string          `json:"host"`
	Port     json.RawMessage `json:"port"`
	Username string          `json:"username"`
	Password string          `json:"password"`
	From     string          `json:"from"`
	Mode     string          `json:"mode"`
	Verify   json.RawMessage `json:"verify"`
	Auth     string          `json:"auth"`
}

// config builds and checks the server it names; nil when it names none.
func (f smtpFile) config() (*smtpConfig, error) {
	if strings.TrimSpace(f.Host) == "" {
		return nil, nil
	}
	c := &smtpConfig{Host: f.Host, Username: f.Username, Password: f.Password, From: f.From, Mode: f.Mode, Auth: f.Auth, Verify: true}
	if s := unquote(f.Port); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, fmt.Errorf("port %q is not a port", s)
		}
		c.Port = n
	}
	if s := unquote(f.Verify); s != "" {
		b, err := strconv.ParseBool(s)
		if err != nil {
			return nil, fmt.Errorf("verify %q is not a boolean", s)
		}
		c.Verify = b
	}
	if err := c.normalise(); err != nil {
		return nil, err
	}
	return c, nil
}

// unquote is a JSON scalar as text: "587" and 587 alike, "" for null or absent.
func unquote(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return strings.TrimSpace(str)
	}
	return s
}

// loadSMTPFile reads the file; a missing one is no server, not an error.
func loadSMTPFile(path string) (*smtpConfig, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- APPRISE_SMTP_FILE, a path the operator sets
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(raw)) == "" {
		return nil, nil
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	var f smtpFile
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c, err := f.config()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// mailServer is the SMTP server in use and where it came from, swapped whole
// on a reload so a send never sees half of one.
type mailServer struct {
	cfg    *smtpConfig
	source string // file, env or none
}

type mailHolder struct{ p atomic.Pointer[mailServer] }

func (h *mailHolder) get() *mailServer {
	if m := h.p.Load(); m != nil {
		return m
	}
	return &mailServer{source: "none"}
}

func (h *mailHolder) set(c *smtpConfig, source string) {
	if !c.configured() {
		source = "none"
	}
	h.p.Store(&mailServer{cfg: c, source: source})
}

// reload re-reads APPRISE_SMTP_FILE; on an error the current server stays.
func (s *server) reload() {
	if s.cfg.smtpFile == "" {
		slog.Info("SIGHUP: no APPRISE_SMTP_FILE to reload")
		return
	}
	c, err := loadSMTPFile(s.cfg.smtpFile)
	if err != nil {
		slog.Error("SIGHUP: SMTP file not loaded; keeping the current server", "err", err)
		return
	}
	s.mail.set(c, "file")
	if c.configured() {
		slog.Info("SIGHUP: SMTP server loaded", "host", c.Host, "port", c.Port, "mode", c.Mode)
	} else {
		slog.Info("SIGHUP: the SMTP file names no server")
	}
}
