package notify

import (
	"errors"
	"net"
	"net/smtp"
)

// OAuth2 for SMTP (?auth=oauth2 on a mailto URL): Microsoft 365 and Gmail
// accept SASL XOAUTH2 with an access token in place of a password. The token
// is used as given; providers' access tokens usually expire (an hour for
// Google and Microsoft), so this suits a long-lived token, or a caller that
// refreshes it and sends the new one.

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
