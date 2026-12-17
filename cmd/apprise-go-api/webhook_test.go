package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
)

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
