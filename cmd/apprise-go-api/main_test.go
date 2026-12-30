package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	apprise "github.com/unraid/apprise-go"
	"github.com/unraid/apprise-go/internal/notify"
)

const testToken = "0123456789abcdef-test"

func testConfig(t *testing.T, env map[string]string) config {
	t.Helper()
	if _, ok := env["APPRISE_TOKEN"]; !ok {
		env["APPRISE_TOKEN"] = testToken
	}
	cfg, err := loadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func post(t *testing.T, h http.Handler, token string, body any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/notify", bytes.NewReader(raw))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// The guarantee the whole design rests on: apprise-go's HTTP plugins send
// through http.DefaultClient's transport, so the egress filter sees them. If
// an apprise-go bump stops honoring it, this fails rather than the filter
// silently doing nothing.
func TestHTTPPluginsGoThroughTheEgressFilter(t *testing.T) {
	var hits atomic.Int32
	var got atomic.Value
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		b, _ := io.ReadAll(r.Body)
		got.Store(string(b))
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	u, _ := url.Parse(target.URL)
	notifyURL := "json://" + u.Host + "/hook"

	saved, savedClient := http.DefaultTransport, http.DefaultClient.Transport
	defer func() { http.DefaultTransport, http.DefaultClient.Transport = saved, savedClient }()

	// Loopback is refused by default.
	installEgress(nil)
	code, out := post(t, newServer(testConfig(t, map[string]string{})).routes(), testToken,
		map[string]any{"urls": []string{notifyURL}, "body": "hello"})
	if code != http.StatusBadGateway || hits.Load() != 0 {
		t.Fatalf("loopback: want 502 and no request, got %d, %d hits, %v", code, hits.Load(), out)
	}
	if msg := fmt.Sprint(out["results"]); !strings.Contains(msg, "not a public address") {
		t.Errorf("loopback: error should name the filter: %s", msg)
	}

	// And reached once allowed.
	installEgress([]netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")})
	code, out = post(t, newServer(testConfig(t, map[string]string{})).routes(), testToken,
		map[string]any{"urls": []string{notifyURL}, "title": "t", "body": "hello"})
	if code != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("allowed: want 200 and one request, got %d, %d hits, %v", code, hits.Load(), out)
	}
	if s, _ := got.Load().(string); !strings.Contains(s, "hello") {
		t.Errorf("target got %q", s)
	}
}

func TestCheckAddr(t *testing.T) {
	allow := []netip.Prefix{netip.MustParsePrefix("10.1.2.0/24")}
	for addr, ok := range map[string]bool{
		"93.184.215.14:443":        true,
		"[2606:4700::1111]:443":    true,
		"127.0.0.1:80":             false,
		"10.0.0.1:80":              false,
		"10.1.2.3:80":              true, // allowed CIDR
		"172.16.0.1:80":            false,
		"192.168.1.1:80":           false,
		"169.254.169.254:80":       false, // cloud metadata
		"100.64.0.1:80":            false,
		"0.0.0.0:80":               false,
		"255.255.255.255:80":       false,
		"[::1]:80":                 false,
		"[fd00::1]:80":             false,
		"[fe80::1]:80":             false,
		"[::ffff:127.0.0.1]:80":    false, // v4-mapped loopback
		"[64:ff9b::a00:1]:80":      false, // NAT64 of 10.0.0.1
		"[64:ff9b::5db8:d70e]:443": true,  // NAT64 of a public address
		"[2001:db8::1]:80":         false,
		"[fe80::1%25eth0]:80":      false,
		"not-an-address:80":        false,
		"192.0.2.1:80":             false,
		"[64:ff9b:1::a00:1]:80":    false,
	} {
		err := checkAddr(addr, allow)
		if (err == nil) != ok {
			t.Errorf("%s: allowed=%v, err=%v", addr, err == nil, err)
		}
	}
}

func TestOnlyEnabledSchemesAreAccepted(t *testing.T) {
	sent := 0
	s := newServer(testConfig(t, map[string]string{}))
	s.deliver = func(string, string, ...apprise.Option) error { sent++; return nil }
	h := s.routes()

	for _, u := range []string{
		"irc://irc.example.com/#chan",    // socket: not on by default
		"mailtos://u:p@smtp.example.com", // socket
		"windows://",                     // local
		"nope://x",                       // unsupported
		"no-scheme",
	} {
		code, out := post(t, h, testToken, map[string]any{"urls": []string{"json://example.com", u}, "body": "b"})
		if code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(out["error"]), "urls[1]") {
			t.Errorf("%s: want 400 naming urls[1], got %d %v", u, code, out)
		}
	}
	if sent != 0 {
		t.Errorf("a rejected request sent %d notifications", sent)
	}

	// A socket scheme named explicitly is accepted.
	s = newServer(testConfig(t, map[string]string{"APPRISE_SCHEMES": "@http,mailtos"}))
	s.deliver = func(string, string, ...apprise.Option) error { sent++; return nil }
	code, out := post(t, s.routes(), testToken, map[string]any{"urls": []string{"mailtos://u:p@smtp.example.com?to=a@example.com"}, "body": "b"})
	if code != http.StatusOK || sent != 1 {
		t.Errorf("explicit mailtos: got %d %v, sent %d", code, out, sent)
	}
}

func TestEnabledSchemes(t *testing.T) {
	def, err := enabledSchemes("")
	if err != nil {
		t.Fatal(err)
	}
	for s, c := range def {
		if c != classHTTP {
			t.Errorf("default set includes %s (%s)", s, c)
		}
	}
	for _, s := range []string{"slack", "workflows", "discord", "json", "jsons", "ntfys", "pagerduty", "opsgenie", "tgram"} {
		if _, ok := def[s]; !ok {
			t.Errorf("default set lacks %s", s)
		}
	}
	for _, s := range []string{"mailto", "irc", "amqp", "syslog", "windows", "dbus"} {
		if _, ok := def[s]; ok {
			t.Errorf("default set includes %s", s)
		}
	}
	for _, bad := range []string{"windows", "syslog", "blink1", "nope", " , "} {
		if _, err := enabledSchemes(bad); err == nil {
			t.Errorf("APPRISE_SCHEMES=%q: expected an error", bad)
		}
	}
	only, err := enabledSchemes("slack, MAILTOS")
	if err != nil || len(only) != 2 || only["mailtos"] != classSocket {
		t.Errorf("explicit list: %v, %v", only, err)
	}
}

func TestAuth(t *testing.T) {
	h := newServer(testConfig(t, map[string]string{})).routes()
	for _, tok := range []string{"", "wrong-token-wrong-token"} {
		if code, _ := post(t, h, tok, map[string]any{"urls": []string{"json://example.com"}, "body": "b"}); code != http.StatusUnauthorized {
			t.Errorf("token %q: got %d", tok, code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/health", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("health needs no token: got %d", rec.Code)
	}
	if _, err := loadConfig(func(k string) string { return map[string]string{"APPRISE_TOKEN": "short"}[k] }); err == nil {
		t.Error("a short token should be refused")
	}
}

func TestAuthModes(t *testing.T) {
	notify := func(h http.Handler, set func(*http.Request)) int {
		raw, _ := json.Marshal(map[string]any{"urls": []string{"json://example.com"}, "body": "b"})
		req := httptest.NewRequest("POST", "/notify", bytes.NewReader(raw))
		set(req)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	sent := func(cfg config) http.Handler {
		s := newServer(cfg)
		s.deliver = func(string, string, ...apprise.Option) error { return nil }
		return s.routes()
	}

	h := sent(testConfig(t, map[string]string{}))
	for name, tc := range map[string]struct {
		set  func(*http.Request)
		want int
	}{
		"bearer":               {func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+testToken) }, http.StatusOK},
		"basic, any user":      {func(r *http.Request) { r.SetBasicAuth("apprise", testToken) }, http.StatusOK},
		"basic, no user":       {func(r *http.Request) { r.SetBasicAuth("", testToken) }, http.StatusOK},
		"basic, token as user": {func(r *http.Request) { r.SetBasicAuth(testToken, "") }, http.StatusUnauthorized},
		"basic, wrong":         {func(r *http.Request) { r.SetBasicAuth("apprise", "wrong-token-wrong-token") }, http.StatusUnauthorized},
		"bearer, empty":        {func(r *http.Request) { r.Header.Set("Authorization", "Bearer ") }, http.StatusUnauthorized},
		"none":                 {func(*http.Request) {}, http.StatusUnauthorized},
	} {
		if got := notify(h, tc.set); got != tc.want {
			t.Errorf("%s: got %d, want %d", name, got, tc.want)
		}
	}

	open := sent(testConfig(t, map[string]string{"APPRISE_AUTH": "none", "APPRISE_TOKEN": ""}))
	if got := notify(open, func(*http.Request) {}); got != http.StatusOK {
		t.Errorf("APPRISE_AUTH=none: got %d", got)
	}
	for name, env := range map[string]map[string]string{
		"none with a token": {"APPRISE_AUTH": "none", "APPRISE_TOKEN": testToken},
		"unknown mode":      {"APPRISE_AUTH": "basic", "APPRISE_TOKEN": testToken},
		"token, none set":   {"APPRISE_AUTH": "token"},
	} {
		if _, err := loadConfig(func(k string) string { return env[k] }); err == nil {
			t.Errorf("%s: should be refused", name)
		}
	}
}

func TestURLsAsString(t *testing.T) {
	for in, want := range map[string][]string{
		"json://a.com":                                         {"json://a.com"},
		"json://a.com,json://b.com":                            {"json://a.com", "json://b.com"},
		" json://a.com ;  json://b.com, ":                      {"json://a.com", "json://b.com"},
		"json://a.com\njson://b.com":                           {"json://a.com", "json://b.com"},
		"mailtos://u:p@x.com?to=a@x.com,b@x.com, json://b.com": {"mailtos://u:p@x.com?to=a@x.com,b@x.com", "json://b.com"},
		"json://[::1]":                                         {"json://[::1]"},
		"nonsense, more":                                       {"nonsense", "more"},
		"":                                                     nil,
	} {
		if got := splitURLs(in); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("splitURLs(%q) = %q, want %q", in, got, want)
		}
	}

	// The Apprise API's stateless /notify request, as doco-cd sends it.
	s := newServer(testConfig(t, map[string]string{}))
	var got []string
	s.deliver = func(u, _ string, _ ...apprise.Option) error { got = append(got, u); return nil }
	body := map[string]any{"urls": "json://a.com,json://b.com", "title": "✅ Deployment completed", "body": "b", "type": "success"}
	if code, out := post(t, s.routes(), testToken, body); code != http.StatusOK || len(got) != 2 {
		t.Errorf("string urls: got %d %v, sent %q", code, out, got)
	}
	if code, _ := post(t, s.routes(), testToken, map[string]any{"urls": 42, "body": "b"}); code != http.StatusBadRequest {
		t.Errorf("urls of the wrong type: got %d", code)
	}
}

func TestRequestValidation(t *testing.T) {
	s := newServer(testConfig(t, map[string]string{"APPRISE_MAX_TARGETS": "2"}))
	s.deliver = func(string, string, ...apprise.Option) error { t.Error("nothing should be sent"); return nil }
	h := s.routes()
	ok := []string{"json://example.com"}
	for name, body := range map[string]any{
		"attachments refused": map[string]any{"urls": ok, "body": "b", "attach": []string{"http://169.254.169.254/"}},
		"empty body":          map[string]any{"urls": ok, "body": " "},
		"no urls":             map[string]any{"body": "b"},
		"too many":            map[string]any{"urls": []string{"json://a.com", "json://b.com", "json://c.com"}, "body": "b"},
		"bad type":            map[string]any{"urls": ok, "body": "b", "type": "panic"},
		"bad format":          map[string]any{"urls": ok, "body": "b", "format": "rtf"},
	} {
		if code, out := post(t, h, testToken, body); code != http.StatusBadRequest {
			t.Errorf("%s: got %d %v", name, code, out)
		}
	}
}

func TestPartialFailureReportsEachTarget(t *testing.T) {
	s := newServer(testConfig(t, map[string]string{}))
	s.deliver = func(u, _ string, _ ...apprise.Option) error {
		if strings.Contains(u, "bad") {
			return errors.New("boom")
		}
		return nil
	}
	code, out := post(t, s.routes(), testToken, map[string]any{"urls": []string{"json://good.com", "jsons://bad.com"}, "body": "b"})
	if code != http.StatusBadGateway || out["sent"] != 1.0 || out["failed"] != 1.0 {
		t.Fatalf("got %d %v", code, out)
	}
	res := out["results"].([]any)
	if r := res[1].(map[string]any); r["scheme"] != "jsons" || r["ok"] != false || r["error"] != "boom" {
		t.Errorf("result: %v", r)
	}
}

// Notification URLs are credentials; no error may carry one back.
func TestRedact(t *testing.T) {
	target := "slack://T000/B000/XXXXSECRETXXXX/#alerts"
	for _, err := range []error{
		errors.New("send to " + target + " failed"),
		&url.Error{Op: "Post", URL: "https://hooks.slack.com/services/T000/B000/XXXXSECRETXXXX", Err: errors.New("dial tcp: refused")},
		errors.New(`mailtos://user:hunter2@smtp.example.com:465?to=a@b.c: auth failed`),
		errors.New("POST https://api.example.com/v1/send?token=XXXXSECRETXXXX: 500"),
	} {
		got := redact(err, target)
		for _, secret := range []string{"XXXXSECRETXXXX", "hunter2", "T000/B000"} {
			if strings.Contains(got, secret) {
				t.Errorf("%q leaks %q", got, secret)
			}
		}
	}
	if got := redact(errors.New("POST https://api.example.com/v1/x: 500"), ""); !strings.Contains(got, "api.example.com") {
		t.Errorf("the host should survive redaction: %q", got)
	}
}

func TestSMTPGoesThroughTheEgressFilter(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var hits atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			hits.Add(1)
			_ = c.Close()
		}
	}()
	saved, savedClient, savedControl := http.DefaultTransport, http.DefaultClient.Transport, notify.DialControl
	defer func() {
		http.DefaultTransport, http.DefaultClient.Transport, notify.DialControl = saved, savedClient, savedControl
	}()

	installEgress(nil)
	s := newServer(testConfig(t, map[string]string{"APPRISE_SCHEMES": "mailto"}))
	code, out := post(t, s.routes(), testToken, map[string]any{
		"urls": []string{"mailto://" + ln.Addr().String() + "/to@example.com?from=a@example.com&mode=insecure"}, "body": "hello"})
	if code == http.StatusOK || hits.Load() != 0 {
		t.Fatalf("loopback SMTP: want a refusal and no connection, got %d, %d connections, %v", code, hits.Load(), out)
	}
	if msg := fmt.Sprint(out["results"]); !strings.Contains(msg, "not a public address") {
		t.Errorf("loopback SMTP: error should name the filter: %s", msg)
	}
}
