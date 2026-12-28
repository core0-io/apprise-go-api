package notify

import (
	"net/smtp"
	"strings"
	"testing"
)

func TestMailtoAuthOption(t *testing.T) {
	for raw, want := range map[string]bool{
		"mailtos://user:pass@smtp.example.com/to@example.com":             false,
		"mailtos://user:pass@smtp.example.com/to@example.com?auth=plain":  false,
		"mailtos://user:tok@smtp.example.com/to@example.com?auth=oauth2":  true,
		"mailtos://user:tok@smtp.example.com/to@example.com?auth=XOAUTH2": true,
	} {
		parsed, err := ParseURL(raw)
		if err != nil {
			t.Fatal(err)
		}
		m, err := NewMailtoTarget(parsed)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if m.oauth2 != want {
			t.Errorf("%s: oauth2 = %v, want %v", raw, m.oauth2, want)
		}
	}
	parsed, _ := ParseURL("mailtos://user:pass@smtp.example.com/to@example.com?auth=cram")
	if _, err := NewMailtoTarget(parsed); err == nil || !strings.Contains(err.Error(), "invalid auth") {
		t.Fatalf("err = %v, want invalid auth", err)
	}
}

func TestXOAUTH2(t *testing.T) {
	mech, resp, err := xoauth2{user: "a@b.c", token: "tok"}.Start(&smtp.ServerInfo{Name: "smtp.example.com", TLS: true})
	if err != nil || mech != "XOAUTH2" || string(resp) != "user=a@b.c\x01auth=Bearer tok\x01\x01" {
		t.Fatalf("Start = %q, %q, %v", mech, resp, err)
	}
	if _, _, err := (xoauth2{user: "a", token: "t"}).Start(&smtp.ServerInfo{Name: "smtp.example.com"}); err == nil {
		t.Fatal("sent the token over a plain-text connection")
	}
	if _, _, err := (xoauth2{user: "a", token: "t"}).Start(&smtp.ServerInfo{Name: "127.0.0.1"}); err != nil {
		t.Fatalf("localhost refused: %v", err)
	}
}
