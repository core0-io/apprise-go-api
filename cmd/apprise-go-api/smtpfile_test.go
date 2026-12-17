package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadSMTPFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "smtp.json")

	t.Run("missing file is no server", func(t *testing.T) {
		if c, err := loadSMTPFile(filepath.Join(dir, "absent.json")); c != nil || err != nil {
			t.Fatalf("got %+v, %v", c, err)
		}
	})
	t.Run("no host is no server", func(t *testing.T) {
		writeFile(t, p, `{"host": "", "port": ""}`)
		if c, err := loadSMTPFile(p); c != nil || err != nil {
			t.Fatalf("got %+v, %v", c, err)
		}
	})
	t.Run("strings as a template renders them", func(t *testing.T) {
		writeFile(t, p, `{"host":"smtp.example.com","port":"2525","username":"relay","password":"p\"w","from":"Alerts <a@example.com>","mode":"starttls","verify":"false","auth":""}`)
		c, err := loadSMTPFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if c.Port != 2525 || c.Verify || c.Password != `p"w` || c.Auth != "plain" {
			t.Fatalf("got %+v", c)
		}
	})
	t.Run("numbers and booleans", func(t *testing.T) {
		writeFile(t, p, `{"host":"smtp.example.com","port":465,"from":"a@example.com","mode":"ssl","verify":true}`)
		if c, err := loadSMTPFile(p); err != nil || c.Port != 465 || !c.Verify {
			t.Fatalf("got %+v, %v", c, err)
		}
	})
	t.Run("defaults", func(t *testing.T) {
		writeFile(t, p, `{"host":"smtp.example.com","from":"a@example.com"}`)
		if c, err := loadSMTPFile(p); err != nil || c.Port != 587 || c.Mode != "starttls" || !c.Verify {
			t.Fatalf("got %+v, %v", c, err)
		}
	})
	for name, body := range map[string]string{
		"unknown field":         `{"host":"h","from":"a@b.c","hots":"x"}`,
		"bad port":              `{"host":"h","from":"a@b.c","port":"x"}`,
		"username, no password": `{"host":"h","from":"a@b.c","username":"u"}`,
		"not json":              `host=h`,
	} {
		t.Run(name, func(t *testing.T) {
			writeFile(t, p, body)
			if _, err := loadSMTPFile(p); err == nil {
				t.Fatal("no error")
			}
		})
	}
}

func TestSMTPFileOrEnvNotBoth(t *testing.T) {
	env := map[string]string{"APPRISE_TOKEN": testToken, "APPRISE_SMTP_FILE": "/x", "APPRISE_SMTP_HOST": "h"}
	if _, err := loadConfig(func(k string) string { return env[k] }); err == nil {
		t.Fatal("both accepted")
	}
}

func emailSettings(t *testing.T, h http.Handler) map[string]any {
	t.Helper()
	req := httptest.NewRequest("GET", "/email", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func TestReload(t *testing.T) {
	p := filepath.Join(t.TempDir(), "smtp.json")
	writeFile(t, p, `{"host":"one.example.com","from":"a@example.com","username":"u","password":"secret-one"}`)
	s := newServer(testConfig(t, map[string]string{"APPRISE_SMTP_FILE": p}))
	h := s.routes()
	if got := emailSettings(t, h); got["host"] != "one.example.com" || got["source"] != "file" {
		t.Fatalf("start: %v", got)
	}

	writeFile(t, p, `{"host":"two.example.com","from":"a@example.com","mode":"ssl"}`)
	s.reload()
	if got := emailSettings(t, h); got["host"] != "two.example.com" || got["port"] != float64(465) {
		t.Fatalf("after reload: %v", got)
	}

	writeFile(t, p, `{"host":"three.example.com"}`) // no from: invalid
	s.reload()
	if got := emailSettings(t, h); got["host"] != "two.example.com" {
		t.Fatalf("a bad file replaced the server: %v", got)
	}

	writeFile(t, p, `{}`)
	s.reload()
	if got := emailSettings(t, h); got["configured"] != false || got["source"] != "none" {
		t.Fatalf("emptied: %v", got)
	}
}

func TestEmailCheck(t *testing.T) {
	h := newServer(testConfig(t, map[string]string{})).routes()
	check := func(body string) (int, map[string]any) {
		req := httptest.NewRequest("POST", "/email/check", bytes.NewReader([]byte(body)))
		req.Header.Set("Authorization", "Bearer "+testToken)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	code, out := check(`{"host":"smtp.example.com","port":"465","mode":"ssl","from":"a@example.com","username":"u","password":"never-echoed"}`)
	if code != http.StatusOK || out["port"] != float64(465) || out["auth"] != "plain" {
		t.Fatalf("%d %v", code, out)
	}
	if raw, _ := json.Marshal(out); strings.Contains(string(raw), "never-echoed") {
		t.Fatalf("password echoed: %s", raw)
	}
	for _, bad := range []string{`{}`, `{"host":"h"}`, `{"host":"h","from":"a@b.c","mode":"tls"}`, `{"host":"h","from":"a@b.c","x":1}`} {
		if code, _ := check(bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, code)
		}
	}
	// nothing was kept
	if got := emailSettings(t, h); got["configured"] != false {
		t.Fatalf("check changed the server: %v", got)
	}
}
