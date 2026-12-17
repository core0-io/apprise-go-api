package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// POST /webhook delivers a payload the caller has already rendered -- a Slack
// attachment, a Teams MessageCard, a webhook body -- to one URL, through the
// egress filter. It is for receivers whose format Apprise's title-and-body
// model would flatten. With it, every caller-supplied URL leaves through this
// one filtered service, and the caller never dials one itself.
//
// One attempt per request. The status says whether trying again could help,
// so the caller, which owns delivery policy, can retry or give up:
//
//	200  the receiver answered 2xx
//	422  the receiver answered a 4xx that retrying cannot fix
//	502  a 5xx, 408 or 429, a refused address, or no answer: retryable

type webhookRequest struct {
	URL       string          `json:"url"`
	Body      json.RawMessage `json:"body"`
	UserAgent string          `json:"user_agent"`
}

type webhookResponse struct {
	OK        bool   `json:"ok"`
	Status    int    `json:"status,omitempty"`
	Retryable bool   `json:"retryable"`
	Error     string `json:"error,omitempty"`
}

func (s *server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req webhookRequest
	if err := dec.Decode(&req); err != nil {
		badRequest(w, "invalid request: "+err.Error())
		return
	}
	u, err := url.Parse(req.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		badRequest(w, "url must be an absolute http or https URL")
		return
	}
	// The body is JSON as given, or a string carrying JSON, which is posted
	// as its contents.
	body := []byte(req.Body)
	var asString string
	if json.Unmarshal(body, &asString) == nil {
		body = []byte(asString)
	}
	if len(bytes.TrimSpace(body)) == 0 || !json.Valid(body) {
		badRequest(w, "body must be JSON")
		return
	}
	ua := req.UserAgent
	if ua == "" {
		ua = "apprise-go-api/" + version
	}
	if strings.ContainsAny(ua, "\r\n") || len(ua) > 200 {
		badRequest(w, "user_agent must be one short line")
		return
	}

	resp := s.post(r, u.String(), body, ua)
	status := http.StatusOK
	switch {
	case resp.OK:
	case resp.Retryable:
		status = http.StatusBadGateway
	default:
		status = http.StatusUnprocessableEntity
	}
	attrs := []any{"host", u.Hostname(), "ok", resp.OK, "status", resp.Status}
	if resp.OK {
		slog.Info("webhook", attrs...)
	} else {
		slog.Warn("webhook", append(attrs, "retryable", resp.Retryable, "error", resp.Error)...)
	}
	writeJSON(w, status, resp)
}

func (s *server) post(r *http.Request, target string, body []byte, ua string) webhookResponse {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return webhookResponse{Error: redact(err, target)}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", ua)
	client := &http.Client{
		Transport: s.webhookTransport(),
		Timeout:   30 * time.Second,
		// A redirect is not followed: no receiver this serves needs one, and
		// following would change method and body under the caller.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		return webhookResponse{Retryable: true, Error: redact(err, target)}
	}
	defer res.Body.Close()
	snippet, _ := io.ReadAll(io.LimitReader(res.Body, 300))
	out := webhookResponse{Status: res.StatusCode}
	switch c := res.StatusCode; {
	case c >= 200 && c < 300:
		out.OK = true
	case c == http.StatusRequestTimeout || c == http.StatusTooManyRequests || c >= 500:
		out.Retryable = true
		out.Error = fmt.Sprintf("receiver answered HTTP %d", c)
	default:
		out.Error = fmt.Sprintf("receiver answered HTTP %d", c)
		if utf8.Valid(snippet) && len(snippet) > 0 {
			out.Error += ": " + redact(errors.New(strings.TrimSpace(string(snippet))), target)
		}
	}
	return out
}

// webhookTransport is the egress-filtered transport installEgress put in
// place; a test may swap http.DefaultClient.Transport, and is honored.
func (s *server) webhookTransport() http.RoundTripper {
	if t := http.DefaultClient.Transport; t != nil {
		return t
	}
	return http.DefaultTransport
}
