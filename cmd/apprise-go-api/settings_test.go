package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	apprise "github.com/unraid/apprise-go"
)

// fakeConsul serves one KV key with blocking queries.
type fakeConsul struct {
	mu      sync.Mutex
	cond    *sync.Cond
	value   []byte
	index   uint64
	present bool
	tokens  []string
}

func newFakeConsul(t *testing.T) (*fakeConsul, string) {
	f := &fakeConsul{index: 1}
	f.cond = sync.NewCond(&f.mu)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.tokens = append(f.tokens, r.Header.Get("X-Consul-Token"))
		switch r.Method {
		case http.MethodGet:
			if want, _ := strconv.ParseUint(r.URL.Query().Get("index"), 10, 64); want > 0 {
				deadline := time.Now().Add(2 * time.Second)
				for f.index <= want && time.Now().Before(deadline) {
					go func() { time.Sleep(50 * time.Millisecond); f.cond.Broadcast() }()
					f.cond.Wait()
				}
			}
			w.Header().Set("X-Consul-Index", strconv.FormatUint(f.index, 10))
			if !f.present {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{"Value": base64.StdEncoding.EncodeToString(f.value)}})
		case http.MethodPut:
			f.value, _ = io.ReadAll(r.Body)
			f.present = true
			f.index++
			f.cond.Broadcast()
			_, _ = io.WriteString(w, "true")
		case http.MethodDelete:
			f.present, f.value = false, nil
			f.index++
			f.cond.Broadcast()
			_, _ = io.WriteString(w, "true")
		}
	}))
	t.Cleanup(srv.Close)
	return f, srv.URL
}

func (f *fakeConsul) raw() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.value)
}

const settingsKey = "an-at-least-32-character-sealing-key"

func settingsEnv(consul string) map[string]string {
	return map[string]string{
		"APPRISE_SMTP_HOST":     "email-smtp.us-west-2.amazonaws.com",
		"APPRISE_SMTP_FROM":     "noreply@example.com",
		"APPRISE_SMTP_USERNAME": "AKIAEXAMPLE",
		"APPRISE_SMTP_PASSWORD": "ses-secret",
		"APPRISE_CONSUL_ADDR":   consul,
		"APPRISE_CONSUL_TOKEN":  "consul-acl-token",
		"APPRISE_SETTINGS_KEY":  settingsKey,
		"APPRISE_ADMIN_TOKEN":   "admin-token-0123456789",
	}
}

func newSettingsServer(t *testing.T, env map[string]string) (*server, *[]string) {
	t.Helper()
	st, err := loadSettingsStore(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	s := newServer(testConfig(t, env))
	s.settings = st
	var urls []string
	s.deliver = func(u, _ string, _ ...apprise.Option) error { urls = append(urls, u); return nil }
	return s, &urls
}

func call(t *testing.T, h http.Handler, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var r io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		r = strings.NewReader(string(raw))
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestRuntimeSMTPSettings(t *testing.T) {
	fc, consul := newFakeConsul(t)
	// The egress filter is on, as in production: Consul is on loopback here,
	// and must still be reachable.
	saved, savedClient := http.DefaultTransport, http.DefaultClient.Transport
	defer func() { http.DefaultTransport, http.DefaultClient.Transport = saved, savedClient }()
	installEgress(nil)

	s, urls := newSettingsServer(t, settingsEnv(consul))
	h := s.routes()
	const admin = "admin-token-0123456789"

	// The sending token cannot change settings when an admin token is set.
	if code, _ := call(t, h, "PUT", "/email/settings", testToken, map[string]any{"host": "x", "from": "a@b.c"}); code != http.StatusUnauthorized {
		t.Fatalf("send token on PUT: got %d", code)
	}

	code, out := call(t, h, "PUT", "/email/settings", admin, map[string]any{
		"host": "smtp.customer.example", "port": 2525, "username": "relay", "password": "relay-secret",
		"from": "Alerts <alerts@customer.example>", "mode": "starttls",
	})
	if code != http.StatusOK || out["source"] != "custom" || out["username"] != "relay" {
		t.Fatalf("PUT: %d %v", code, out)
	}
	if raw := fc.raw(); strings.Contains(raw, "relay-secret") || !strings.Contains(raw, "sealed_password") {
		t.Errorf("Consul holds the password in the clear, or not at all: %s", raw)
	}
	if fc.tokens[len(fc.tokens)-1] != "consul-acl-token" {
		t.Errorf("Consul token not sent")
	}

	call(t, h, "POST", "/email", testToken, map[string]any{"to": []string{"a@example.com"}, "body": "x"})
	if len(*urls) != 1 || !strings.Contains((*urls)[0], "smtp.customer.example:2525") || !strings.Contains((*urls)[0], "relay-secret") {
		t.Fatalf("mail should go through the custom server: %v", *urls)
	}

	// Editing without a password keeps it, for the same username.
	if code, out := call(t, h, "PUT", "/email/settings", admin, map[string]any{
		"host": "smtp2.customer.example", "username": "relay", "from": "alerts@customer.example",
	}); code != http.StatusOK || out["host"] != "smtp2.customer.example" {
		t.Fatalf("PUT without password: %d %v", code, out)
	}
	if c := s.settings.current(); c.Password != "relay-secret" {
		t.Errorf("password not kept: %q", c.Password)
	}
	// But a new username needs one.
	if code, _ := call(t, h, "PUT", "/email/settings", admin, map[string]any{
		"host": "smtp2.customer.example", "username": "other", "from": "alerts@customer.example",
	}); code != http.StatusBadRequest {
		t.Errorf("new username without password: got %d", code)
	}

	// Another instance sees the change through its watch.
	other, otherURLs := newSettingsServer(t, settingsEnv(consul))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go other.settings.watch(ctx)
	waitFor(t, func() bool { c, _ := other.smtp(); return c.Host == "smtp2.customer.example" })
	call(t, h, "PUT", "/email/settings", admin, map[string]any{"host": "smtp3.customer.example", "from": "alerts@customer.example", "mode": "ssl"})
	waitFor(t, func() bool { c, _ := other.smtp(); return c.Host == "smtp3.customer.example" && c.Port == 465 })
	call(t, other.routes(), "POST", "/email", testToken, map[string]any{"to": []string{"a@example.com"}, "body": "x"})
	if len(*otherURLs) != 1 || !strings.HasPrefix((*otherURLs)[0], "mailtos://smtp3.customer.example:465") {
		t.Errorf("other instance: %v", *otherURLs)
	}

	// DELETE reverts both to the default.
	if code, out := call(t, h, "DELETE", "/email/settings", admin, nil); code != http.StatusOK || out["source"] != "default" {
		t.Fatalf("DELETE: %d %v", code, out)
	}
	waitFor(t, func() bool { _, src := other.smtp(); return src == "default" })
	_, out = call(t, h, "GET", "/email", testToken, nil)
	if out["username"] != nil || strings.Contains(fmtJSON(out), "ses-secret") {
		t.Errorf("default server's credentials shown: %v", out)
	}
}

// A value the instance cannot open -- another sealing key -- keeps the last
// good one rather than silently sending through the default server.
func TestUnreadableSettingsKeepTheLastGood(t *testing.T) {
	_, consul := newFakeConsul(t)
	s, _ := newSettingsServer(t, settingsEnv(consul))
	const admin = "admin-token-0123456789"
	call(t, s.routes(), "PUT", "/email/settings", admin, map[string]any{"host": "good.example", "from": "a@good.example"})

	env := settingsEnv(consul)
	env["APPRISE_SETTINGS_KEY"] = "a-different-key-of-32-characters-or-more"
	wrong, _ := newSettingsServer(t, env)
	wrong.settings.set(&smtpConfig{Host: "last-good.example", Port: 587, From: "a@b.c", Mode: "starttls"}, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	call(t, s.routes(), "PUT", "/email/settings", admin, map[string]any{"host": "good.example", "username": "u", "password": "p", "from": "a@good.example"})
	wrong.settings.watch(ctx)
	if c, _ := wrong.smtp(); c.Host != "last-good.example" {
		t.Errorf("an unreadable value replaced the last good one: %+v", c)
	}
}

func TestRuntimeSettingsDisabled(t *testing.T) {
	h := newServer(testConfig(t, map[string]string{})).routes()
	if code, _ := call(t, h, "PUT", "/email/settings", testToken, map[string]any{"host": "x", "from": "a@b.c"}); code != http.StatusNotImplemented {
		t.Errorf("got %d", code)
	}
	for name, env := range map[string]map[string]string{
		"addr only": {"APPRISE_CONSUL_ADDR": "http://127.0.0.1:8500"},
		"key only":  {"APPRISE_SETTINGS_KEY": settingsKey},
		"short key": {"APPRISE_CONSUL_ADDR": "http://127.0.0.1:8500", "APPRISE_SETTINGS_KEY": "short"},
	} {
		if _, err := loadSettingsStore(func(k string) string { return env[k] }); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func fmtJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
