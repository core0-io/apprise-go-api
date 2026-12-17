package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	netsmtp "net/smtp"
	"strings"
	"sync"
	"testing"

	apprise "github.com/unraid/apprise-go"
)

type smtpServerInfo = netsmtp.ServerInfo

// fakeSMTP is just enough of an SMTP server for apprise-go's mailto plugin:
// it records the credentials, envelope and message of each session.
type fakeSMTP struct {
	ln       net.Listener
	mu       sync.Mutex
	auths    []string // "user\x00pass"
	rcpts    [][]string
	messages []string
}

func newFakeSMTP(t *testing.T) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return f
}

func (f *fakeSMTP) port() string { _, p, _ := net.SplitHostPort(f.ln.Addr().String()); return p }

func (f *fakeSMTP) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	say := func(s string) { fmt.Fprintf(c, "%s\r\n", s) }
	line := func() string { l, _ := r.ReadString('\n'); return strings.TrimRight(l, "\r\n") }
	var rcpts []string
	say("220 fake ESMTP")
	for {
		cmd := line()
		up := strings.ToUpper(cmd)
		switch {
		case cmd == "":
			return
		case strings.HasPrefix(up, "EHLO"), strings.HasPrefix(up, "HELO"):
			say("250-fake")
			say("250 AUTH PLAIN LOGIN XOAUTH2")
		case strings.HasPrefix(up, "AUTH PLAIN"):
			arg := strings.TrimSpace(cmd[len("AUTH PLAIN"):])
			if arg == "" {
				say("334 ")
				arg = line()
			}
			raw, _ := base64.StdEncoding.DecodeString(arg)
			f.mu.Lock()
			f.auths = append(f.auths, strings.TrimPrefix(string(raw), "\x00"))
			f.mu.Unlock()
			say("235 ok")
		case strings.HasPrefix(up, "AUTH XOAUTH2"):
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(cmd[len("AUTH XOAUTH2"):]))
			f.mu.Lock()
			f.auths = append(f.auths, "XOAUTH2:"+string(raw))
			f.mu.Unlock()
			say("235 ok")
		case strings.HasPrefix(up, "AUTH LOGIN"):
			say("334 VXNlcm5hbWU6")
			u, _ := base64.StdEncoding.DecodeString(line())
			say("334 UGFzc3dvcmQ6")
			p, _ := base64.StdEncoding.DecodeString(line())
			f.mu.Lock()
			f.auths = append(f.auths, string(u)+"\x00"+string(p))
			f.mu.Unlock()
			say("235 ok")
		case strings.HasPrefix(up, "MAIL FROM"):
			rcpts = nil
			say("250 ok")
		case strings.HasPrefix(up, "RCPT TO"):
			rcpts = append(rcpts, strings.Trim(cmd[len("RCPT TO:"):], "<> "))
			say("250 ok")
		case up == "DATA":
			say("354 go")
			var msg strings.Builder
			for l := line(); l != "."; l = line() {
				msg.WriteString(l + "\n")
			}
			f.mu.Lock()
			f.rcpts = append(f.rcpts, rcpts)
			f.messages = append(f.messages, msg.String())
			f.mu.Unlock()
			say("250 queued")
		case up == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func postPath(t *testing.T, h http.Handler, path string, body any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", path, strings.NewReader(string(raw)))
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestEmailGoesThroughTheDefaultServer(t *testing.T) {
	smtp := newFakeSMTP(t)
	password := `p@ss:w/rd?&#%+ "x"`
	cfg := testConfig(t, map[string]string{
		"APPRISE_SMTP_HOST":     "127.0.0.1",
		"APPRISE_SMTP_PORT":     smtp.port(),
		"APPRISE_SMTP_MODE":     "insecure",
		"APPRISE_SMTP_USERNAME": "smtp-user",
		"APPRISE_SMTP_PASSWORD": password,
		"APPRISE_SMTP_FROM":     "Example <noreply@example.com>",
	})
	h := newServer(cfg).routes()

	code, out := postPath(t, h, "/email", map[string]any{
		"to":      []string{"a@example.com", "b@example.com"},
		"subject": "Disk almost full",
		"body":    "<p>wrk-2 at 93%</p>",
	})
	if code != http.StatusOK || out["sent"] != 2.0 {
		t.Fatalf("got %d %v", code, out)
	}
	smtp.mu.Lock()
	defer smtp.mu.Unlock()
	if len(smtp.messages) != 2 {
		t.Fatalf("want one message per recipient, got %d", len(smtp.messages))
	}
	for i, want := range []string{"a@example.com", "b@example.com"} {
		if len(smtp.rcpts[i]) != 1 || smtp.rcpts[i][0] != want {
			t.Errorf("message %d: recipients %v, want only %s", i, smtp.rcpts[i], want)
		}
		if !strings.Contains(smtp.messages[i], "Disk_almost_full") || !strings.Contains(smtp.messages[i], "From: Example <noreply@example.com>") {
			t.Errorf("message %d lacks subject or sender:\n%s", i, smtp.messages[i])
		}
	}
	if len(smtp.auths) == 0 || smtp.auths[0] != "smtp-user\x00"+password {
		t.Errorf("credentials did not survive escaping: %q", smtp.auths)
	}
}

func TestEmailRefusesWhatCouldAddRecipients(t *testing.T) {
	cfg := testConfig(t, map[string]string{"APPRISE_SMTP_HOST": "smtp.example.com", "APPRISE_SMTP_FROM": "noreply@example.com"})
	s := newServer(cfg)
	s.deliver = func(string, string, ...apprise.Option) error { t.Error("nothing should be sent"); return nil }
	h := s.routes()
	for _, to := range []string{
		"a@example.com,evil@example.com",
		"a@example.com evil@example.com",
		"a@example.com;evil@example.com",
		"Name <a@example.com>",
		"a@example.com\r\nBcc: evil@example.com",
		"not-an-address",
		"a@b@example.com",
	} {
		if code, out := postPath(t, h, "/email", map[string]any{"to": []string{to}, "body": "x"}); code != http.StatusBadRequest {
			t.Errorf("%q: got %d %v", to, code, out)
		}
	}
	if code, _ := postPath(t, h, "/email", map[string]any{"to": []string{"a@example.com"}, "subject": "a\r\nBcc: x@y.z", "body": "x"}); code != http.StatusBadRequest {
		t.Errorf("multi-line subject: got %d", code)
	}
}

func TestEmailWithoutAServer(t *testing.T) {
	h := newServer(testConfig(t, map[string]string{})).routes()
	if code, _ := postPath(t, h, "/email", map[string]any{"to": []string{"a@example.com"}, "body": "x"}); code != http.StatusServiceUnavailable {
		t.Errorf("got %d", code)
	}
	req := httptest.NewRequest("GET", "/email", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Errorf("GET /email: %s", rec.Body.String())
	}
}

func TestEmailSettingsNeverShowTheSecret(t *testing.T) {
	cfg := testConfig(t, map[string]string{
		"APPRISE_SMTP_HOST": "email-smtp.us-west-2.amazonaws.com", "APPRISE_SMTP_FROM": "noreply@example.com",
		"APPRISE_SMTP_USERNAME": "AKIAEXAMPLE", "APPRISE_SMTP_PASSWORD": "s3cr3t-value",
	})
	req := httptest.NewRequest("GET", "/email", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	newServer(cfg).routes().ServeHTTP(rec, req)
	body := rec.Body.String()
	if strings.Contains(body, "s3cr3t") || strings.Contains(body, "AKIAEXAMPLE") || !strings.Contains(body, `"port":587`) {
		t.Errorf("GET /email: %s", body)
	}
}

func TestLoadSMTP(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"no from":           {"APPRISE_SMTP_HOST": "h"},
		"bad mode":          {"APPRISE_SMTP_HOST": "h", "APPRISE_SMTP_FROM": "a@b.c", "APPRISE_SMTP_MODE": "tls"},
		"bad port":          {"APPRISE_SMTP_HOST": "h", "APPRISE_SMTP_FROM": "a@b.c", "APPRISE_SMTP_PORT": "99999"},
		"user without pass": {"APPRISE_SMTP_HOST": "h", "APPRISE_SMTP_FROM": "a@b.c", "APPRISE_SMTP_USERNAME": "u"},
		"host with path":    {"APPRISE_SMTP_HOST": "h/x", "APPRISE_SMTP_FROM": "a@b.c"},
	} {
		if _, err := loadSMTP(func(k string) string { return env[k] }); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	c, err := loadSMTP(func(k string) string {
		return map[string]string{"APPRISE_SMTP_HOST": "h", "APPRISE_SMTP_FROM": "a@b.c", "APPRISE_SMTP_MODE": "ssl"}[k]
	})
	if err != nil || c.Port != 465 {
		t.Errorf("ssl default port: %+v %v", c, err)
	}
}

func TestWebhook(t *testing.T) {
	var got struct {
		sync.Mutex
		body, ua, ctype string
	}
	status := http.StatusOK
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.Lock()
		got.body, got.ua, got.ctype = string(b), r.UserAgent(), r.Header.Get("Content-Type")
		got.Unlock()
		w.WriteHeader(status)
		fmt.Fprint(w, `{"error":"no_such_channel"}`)
	}))
	defer target.Close()

	saved, savedClient := http.DefaultTransport, http.DefaultClient.Transport
	defer func() { http.DefaultTransport, http.DefaultClient.Transport = saved, savedClient }()
	h := newServer(testConfig(t, map[string]string{})).routes()

	// Refused by the filter, and retryable (the address may be a mistake
	// fixed later, but nothing about this request is malformed).
	installEgress(nil)
	code, out := postPath(t, h, "/webhook", map[string]any{"url": target.URL + "/hook", "body": map[string]any{"text": "hi"}})
	if code != http.StatusBadGateway || !strings.Contains(fmt.Sprint(out["error"]), "not a public address") {
		t.Fatalf("filtered: %d %v", code, out)
	}

	installEgress([]netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")})
	// A string body is posted as its contents.
	code, out = postPath(t, h, "/webhook", map[string]any{"url": target.URL + "/hook", "body": `{"text":"hi"}`, "user_agent": "example/1.2.3"})
	got.Lock()
	if code != http.StatusOK || got.body != `{"text":"hi"}` || got.ua != "example/1.2.3" || got.ctype != "application/json" {
		t.Errorf("delivered: %d %v; got body=%q ua=%q ctype=%q", code, out, got.body, got.ua, got.ctype)
	}
	got.Unlock()

	for st, want := range map[int]int{
		http.StatusNotFound:           http.StatusUnprocessableEntity,
		http.StatusTooManyRequests:    http.StatusBadGateway,
		http.StatusRequestTimeout:     http.StatusBadGateway,
		http.StatusServiceUnavailable: http.StatusBadGateway,
		http.StatusMovedPermanently:   http.StatusUnprocessableEntity, // never followed
	} {
		status = st
		code, out := postPath(t, h, "/webhook", map[string]any{"url": target.URL, "body": map[string]any{"a": 1}})
		if code != want || out["status"] != float64(st) {
			t.Errorf("receiver %d: got %d %v, want %d", st, code, out, want)
		}
	}

	for name, body := range map[string]any{
		"not json":   map[string]any{"url": target.URL, "body": "plain words"},
		"ftp":        map[string]any{"url": "ftp://example.com/x", "body": map[string]any{}},
		"relative":   map[string]any{"url": "/x", "body": map[string]any{}},
		"no body":    map[string]any{"url": target.URL},
		"extra":      map[string]any{"url": target.URL, "body": map[string]any{}, "headers": map[string]string{"X": "y"}},
		"ua newline": map[string]any{"url": target.URL, "body": map[string]any{}, "user_agent": "a\r\nX-Evil: 1"},
	} {
		if code, out := postPath(t, h, "/webhook", body); code != http.StatusBadRequest {
			t.Errorf("%s: got %d %v", name, code, out)
		}
	}
}

func TestEmailOverOAuth2(t *testing.T) {
	smtp := newFakeSMTP(t)
	cfg := testConfig(t, map[string]string{
		"APPRISE_SMTP_HOST":     "127.0.0.1",
		"APPRISE_SMTP_PORT":     smtp.port(),
		"APPRISE_SMTP_MODE":     "insecure",
		"APPRISE_SMTP_AUTH":     "oauth2",
		"APPRISE_SMTP_USERNAME": "alerts@customer.example",
		"APPRISE_SMTP_PASSWORD": "ya29.bearer-token",
		"APPRISE_SMTP_FROM":     "Example Alerts <alerts@customer.example>",
	})
	s := newServer(cfg)
	s.deliver = func(string, string, ...apprise.Option) error {
		t.Error("oauth2 must not go through apprise-go")
		return nil
	}
	code, out := postPath(t, s.routes(), "/email", map[string]any{
		"to": []string{"a@example.com"}, "subject": "Ünïcode subject", "body": "<p>line one</p>\n<p>line two</p>",
	})
	if code != http.StatusOK {
		t.Fatalf("got %d %v", code, out)
	}
	smtp.mu.Lock()
	defer smtp.mu.Unlock()
	if len(smtp.auths) != 1 || smtp.auths[0] != "XOAUTH2:user=alerts@customer.example\x01auth=Bearer ya29.bearer-token\x01\x01" {
		t.Errorf("XOAUTH2: %q", smtp.auths)
	}
	if len(smtp.rcpts) != 1 || len(smtp.rcpts[0]) != 1 || smtp.rcpts[0][0] != "a@example.com" {
		t.Errorf("recipients: %v", smtp.rcpts)
	}
	msg := smtp.messages[0]
	for _, want := range []string{`From: "Example Alerts" <alerts@customer.example>`, "To: a@example.com", "Subject: =?utf-8?q?", "Content-Type: text/html; charset=utf-8", "line two"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
}

func TestOAuth2RefusesThePlainTextNetwork(t *testing.T) {
	_, _, err := xoauth2{user: "u", token: "t"}.Start(&smtpServerInfo{Name: "smtp.example.com", TLS: false})
	if err == nil {
		t.Error("the token must not go over an unencrypted connection to a remote host")
	}
	if _, _, err := (xoauth2{user: "u", token: "t"}).Start(&smtpServerInfo{Name: "smtp.example.com", TLS: true}); err != nil {
		t.Error(err)
	}
	if _, err := loadSMTP(func(k string) string {
		return map[string]string{"APPRISE_SMTP_HOST": "h", "APPRISE_SMTP_FROM": "a@b.c", "APPRISE_SMTP_AUTH": "oauth2"}[k]
	}); err == nil {
		t.Error("oauth2 without a username and token should be refused")
	}
}
