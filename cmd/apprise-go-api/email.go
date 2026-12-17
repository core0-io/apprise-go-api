package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	apprise "github.com/unraid/apprise-go"
)

// The cluster's SMTP server. It is configured here, once, rather than in
// each service that sends mail: callers POST /email with addresses and never
// hold the credentials, and the mailto plugin (a socket plugin the egress
// filter cannot see) is only ever pointed at an operator-set host. A
// caller-supplied mailto:// URL on /notify stays disabled unless named in
// APPRISE_SCHEMES.
//
// Two layers: the default from APPRISE_SMTP_* (the job's Nomad variable, e.g.
// SES), and a custom server set at runtime from the admin portal through
// PUT /email/settings, kept in Consul KV and followed by every instance
// (settings.go). The custom one wins while it exists; DELETE reverts.

type smtpConfig struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username,omitempty"`
	Password string `json:"-"`
	// From is an address, optionally with a display name: "Example <noreply@example.com>".
	From   string `json:"from"`
	Mode   string `json:"mode"` // starttls, ssl or insecure
	Verify bool   `json:"verify"`
	// Auth is plain (AUTH PLAIN, through apprise-go) or oauth2 (XOAUTH2, the
	// password being a bearer token; smtp_oauth2.go).
	Auth string `json:"auth,omitempty"`
}

func (c *smtpConfig) configured() bool { return c != nil && c.Host != "" }

var defaultSMTPPort = map[string]int{"starttls": 587, "ssl": 465, "insecure": 25}

// normalise fills defaults and checks every field, for the env default and
// for a runtime update alike.
func (c *smtpConfig) normalise() error {
	c.Host = strings.TrimSpace(c.Host)
	c.From = strings.TrimSpace(c.From)
	c.Mode = strings.ToLower(strings.TrimSpace(c.Mode))
	if c.Host == "" {
		return errors.New("host is required")
	}
	if strings.ContainsAny(c.Host, "/?#@ \r\n") || len(c.Host) > 253 {
		return fmt.Errorf("host %q is not a host name", c.Host)
	}
	if c.Mode == "" {
		c.Mode = "starttls"
	}
	p, ok := defaultSMTPPort[c.Mode]
	if !ok {
		return fmt.Errorf("mode %q: want starttls, ssl or insecure", c.Mode)
	}
	if c.Port == 0 {
		c.Port = p
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port %d is not a port", c.Port)
	}
	if c.From == "" {
		return errors.New("from is required")
	}
	if strings.ContainsAny(c.From, "\r\n") {
		return errors.New("from must be one line")
	}
	if _, err := mail.ParseAddress(c.From); err != nil {
		return fmt.Errorf("from: %w", err)
	}
	if (c.Username == "") != (c.Password == "") {
		return errors.New("username and password go together")
	}
	if strings.ContainsAny(c.Username, "\r\n") {
		return errors.New("username must be one line")
	}
	c.Auth = strings.ToLower(strings.TrimSpace(c.Auth))
	switch c.Auth {
	case "", "plain":
		c.Auth = "plain"
	case "oauth2":
		if c.Username == "" {
			return errors.New("oauth2 needs a username and a token (as the password)")
		}
		if strings.ContainsAny(c.Password, "\x01\r\n") {
			return errors.New("the oauth2 token must be one line")
		}
	default:
		return fmt.Errorf("auth %q: want plain or oauth2", c.Auth)
	}
	return nil
}

// loadSMTP reads the default from APPRISE_SMTP_*. No host means no default.
func loadSMTP(getenv func(string) string) (*smtpConfig, error) {
	c := &smtpConfig{
		Host:     getenv("APPRISE_SMTP_HOST"),
		Username: getenv("APPRISE_SMTP_USERNAME"),
		Password: getenv("APPRISE_SMTP_PASSWORD"),
		From:     getenv("APPRISE_SMTP_FROM"),
		Mode:     getenv("APPRISE_SMTP_MODE"),
		Auth:     getenv("APPRISE_SMTP_AUTH"),
		Verify:   true,
	}
	if f := getenv("APPRISE_SMTP_PASSWORD_FILE"); f != "" {
		raw, err := os.ReadFile(f) // #nosec G304 -- an *_FILE path the operator sets, read once at startup
		if err != nil {
			return nil, fmt.Errorf("APPRISE_SMTP_PASSWORD_FILE: %w", err)
		}
		c.Password = strings.TrimRight(string(raw), "\r\n")
	}
	if strings.TrimSpace(c.Host) == "" {
		return nil, nil
	}
	if v := getenv("APPRISE_SMTP_PORT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("APPRISE_SMTP_PORT: %q is not a port", v)
		}
		c.Port = n
	}
	if v := getenv("APPRISE_SMTP_VERIFY"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("APPRISE_SMTP_VERIFY: %q is not a boolean", v)
		}
		c.Verify = b
	}
	if err := c.normalise(); err != nil {
		return nil, fmt.Errorf("APPRISE_SMTP_*: %w", err)
	}
	return c, nil
}

// url is the Apprise mailto URL for one recipient. Credentials go through
// url.UserPassword, so any character in them is escaped; the recipient has
// been validated by validRecipient, so it cannot add others.
func (c *smtpConfig) url(to, format string) string {
	scheme := "mailtos"
	if c.Mode == "insecure" {
		scheme = "mailto"
	}
	u := url.URL{Scheme: scheme, Host: net.JoinHostPort(c.Host, strconv.Itoa(c.Port)), Path: "/"}
	if c.Username != "" {
		u.User = url.UserPassword(c.Username, c.Password)
	}
	q := url.Values{}
	q.Set("to", to)
	q.Set("from", c.From)
	q.Set("mode", c.Mode)
	q.Set("format", format)
	if c.Verify {
		q.Set("verify", "yes")
	} else {
		q.Set("verify", "no")
	}
	// Encode writes a space as "+", which apprise-go reads back literally
	// ("Example+ <…>"); a literal "+" is already %2B, so this is exact.
	u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
	return u.String()
}

// plainAddr is what a recipient may look like: a bare address with none of
// the separators apprise-go would split a recipient list on.
var plainAddr = regexp.MustCompile(`^[^\s,;<>()"'\\]+@[^\s,;<>()"'\\@]+$`)

func validRecipient(addr string) bool {
	if len(addr) > 254 || !plainAddr.MatchString(addr) {
		return false
	}
	parsed, err := mail.ParseAddress(addr)
	return err == nil && parsed.Address == addr
}

type emailRequest struct {
	To      []string `json:"to"`
	Subject string   `json:"subject"`
	Body    string   `json:"body"`
	Format  string   `json:"format"`
}

type emailResult struct {
	To    string `json:"to"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type emailResponse struct {
	Sent    int           `json:"sent"`
	Failed  int           `json:"failed"`
	Results []emailResult `json:"results"`
}

// handleEmailSettings describes the server mail goes through now, without
// its password.
func (s *server) handleEmailSettings(w http.ResponseWriter, _ *http.Request) {
	c, source := s.smtp()
	out := map[string]any{
		"configured":      c.configured(),
		"source":          source,
		"runtime_updates": s.settings != nil,
	}
	if c.configured() {
		out["host"] = c.Host
		out["port"] = c.Port
		out["from"] = c.From
		out["mode"] = c.Mode
		out["verify"] = c.Verify
		out["auth"] = c.Auth
		out["authenticated"] = c.Username != ""
		// The portal edits a custom server and needs its username; the
		// default's is the operator's (an AWS key id for SES), so it is not
		// shown.
		if source == "custom" {
			out["username"] = c.Username
		}
	}
	if d := s.cfg.smtp; d.configured() {
		out["default"] = map[string]any{"host": d.Host, "port": d.Port, "from": d.From, "mode": d.Mode}
	}
	writeJSON(w, http.StatusOK, out)
}

// settingsRequest is a runtime update. A nil password keeps the current
// custom server's, so the portal can edit other fields without seeing it.
type settingsRequest struct {
	Host     string  `json:"host"`
	Port     int     `json:"port"`
	Username string  `json:"username"`
	Password *string `json:"password"`
	From     string  `json:"from"`
	Mode     string  `json:"mode"`
	Verify   *bool   `json:"verify"`
	Auth     string  `json:"auth"`
}

func (s *server) handlePutEmailSettings(w http.ResponseWriter, r *http.Request) {
	if s.settings == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "runtime SMTP settings are not enabled (APPRISE_CONSUL_ADDR and APPRISE_SETTINGS_KEY)"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req settingsRequest
	if err := dec.Decode(&req); err != nil {
		badRequest(w, "invalid request: "+err.Error())
		return
	}
	c := &smtpConfig{Host: req.Host, Port: req.Port, Username: req.Username, From: req.From, Mode: req.Mode, Auth: req.Auth, Verify: true}
	if req.Verify != nil {
		c.Verify = *req.Verify
	}
	switch {
	case req.Password != nil:
		c.Password = *req.Password
	case c.Username != "":
		cur := s.settings.current()
		if cur == nil || cur.Username != c.Username || cur.Auth != normalisedAuth(c.Auth) {
			badRequest(w, "password is required for a new username")
			return
		}
		c.Password = cur.Password
	}
	if err := c.normalise(); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.settings.put(r.Context(), c); err != nil {
		slog.Error("email settings: save", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "could not save the settings"})
		return
	}
	slog.Info("email settings: custom server set", "host", c.Host, "port", c.Port, "mode", c.Mode)
	s.handleEmailSettings(w, r)
}

func (s *server) handleDeleteEmailSettings(w http.ResponseWriter, r *http.Request) {
	if s.settings == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "runtime SMTP settings are not enabled"})
		return
	}
	if err := s.settings.delete(r.Context()); err != nil {
		slog.Error("email settings: delete", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "could not delete the settings"})
		return
	}
	slog.Info("email settings: custom server removed, back to the default")
	s.handleEmailSettings(w, r)
}

// smtp is the server mail goes through now, and where it came from.
func (s *server) smtp() (*smtpConfig, string) {
	if s.settings != nil {
		if c := s.settings.current(); c.configured() {
			return c, "custom"
		}
	}
	if s.cfg.smtp.configured() {
		return s.cfg.smtp, "default"
	}
	return nil, "none"
}

// handleEmail sends one message to each recipient separately, so recipients
// never see one another, and reports on each.
func (s *server) handleEmail(w http.ResponseWriter, r *http.Request) {
	smtp, source := s.smtp()
	if !smtp.configured() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "no SMTP server is configured"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req emailRequest
	if err := dec.Decode(&req); err != nil {
		badRequest(w, "invalid request: "+err.Error())
		return
	}
	switch {
	case len(req.To) == 0:
		badRequest(w, "to is required")
		return
	case len(req.To) > s.cfg.maxTargets:
		badRequest(w, fmt.Sprintf("at most %d recipients per request", s.cfg.maxTargets))
		return
	case strings.TrimSpace(req.Body) == "":
		badRequest(w, "body is required")
		return
	case strings.ContainsAny(req.Subject, "\r\n"):
		badRequest(w, "subject must be one line")
		return
	}
	format := req.Format
	switch format {
	case "":
		format = "html"
	case "html", "text", "markdown":
	default:
		badRequest(w, fmt.Sprintf("format %q: want html, text or markdown", req.Format))
		return
	}
	for i, to := range req.To {
		if !validRecipient(to) {
			badRequest(w, fmt.Sprintf("to[%d]: not a single email address", i))
			return
		}
	}

	opts := []apprise.Option{apprise.WithTitle(req.Subject), apprise.WithInputFormat(format)}
	s.send.Lock()
	defer s.send.Unlock()
	start := time.Now()
	resp := emailResponse{Results: make([]emailResult, len(req.To))}
	for i, to := range req.To {
		u := smtp.url(to, format)
		res := emailResult{To: to, OK: true}
		var err error
		if smtp.Auth == "oauth2" {
			err = s.sendOAuth2(smtp, to, req.Subject, req.Body, format)
		} else {
			err = s.deliver(u, req.Body, opts...)
		}
		if err != nil {
			res.OK, res.Error = false, redact(err, u)
			resp.Failed++
		} else {
			resp.Sent++
		}
		resp.Results[i] = res
	}
	attrs := []any{"server", source, "recipients", len(req.To), "sent", resp.Sent, "ms", time.Since(start).Milliseconds()}
	status := http.StatusOK
	if resp.Failed > 0 {
		status = http.StatusBadGateway
		slog.Warn("email", append(attrs, "failed", resp.Failed, "error", firstEmailError(resp))...)
	} else {
		slog.Info("email", attrs...)
	}
	writeJSON(w, status, resp)
}

func firstEmailError(r emailResponse) string {
	for _, res := range r.Results {
		if !res.OK {
			return res.Error
		}
	}
	return ""
}

// normalisedAuth is how normalise will spell an auth value.
func normalisedAuth(a string) string {
	a = strings.ToLower(strings.TrimSpace(a))
	if a == "" {
		return "plain"
	}
	return a
}
