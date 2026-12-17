// Command apprise-go-api is a minimal HTTP front for apprise-go: POST a list
// of Apprise URLs and a message, and it is delivered to each.
//
// It is stateless: URLs arrive with each request and are never stored or
// logged, so receiver secrets live only with the caller. See README.md for the
// API and the security model.
package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	apprise "github.com/unraid/apprise-go"
)

// version is the image version, set at build time.
var version = "dev"

type config struct {
	listen     string
	token      string
	schemes    map[string]schemeClass
	allow      []netip.Prefix
	maxTargets int
	smtp       *smtpConfig
	adminToken string
}

func loadConfig(getenv func(string) string) (config, error) {
	c := config{listen: getenv("APPRISE_LISTEN"), maxTargets: 20}
	if c.listen == "" {
		c.listen = ":8000"
	}
	c.token = getenv("APPRISE_TOKEN")
	if f := getenv("APPRISE_TOKEN_FILE"); f != "" {
		raw, err := os.ReadFile(f) // #nosec G304 -- an *_FILE path the operator sets, read once at startup
		if err != nil {
			return c, fmt.Errorf("APPRISE_TOKEN_FILE: %w", err)
		}
		c.token = strings.TrimSpace(string(raw))
	}
	if len(c.token) < 16 {
		return c, errors.New("APPRISE_TOKEN (or APPRISE_TOKEN_FILE) must be set, at least 16 characters")
	}
	var err error
	if c.schemes, err = enabledSchemes(getenv("APPRISE_SCHEMES")); err != nil {
		return c, err
	}
	if c.allow, err = parsePrefixes(getenv("APPRISE_ALLOW_CIDRS")); err != nil {
		return c, err
	}
	if v := getenv("APPRISE_MAX_TARGETS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return c, fmt.Errorf("APPRISE_MAX_TARGETS: %q is not a positive integer", v)
		}
		c.maxTargets = n
	}
	if c.smtp, err = loadSMTP(getenv); err != nil {
		return c, err
	}
	c.adminToken = getenv("APPRISE_ADMIN_TOKEN")
	if c.adminToken != "" && len(c.adminToken) < 16 {
		return c, errors.New("APPRISE_ADMIN_TOKEN must be at least 16 characters")
	}
	return c, nil
}

func main() {
	level := slog.LevelInfo
	_ = level.UnmarshalText([]byte(os.Getenv("APPRISE_LOG_LEVEL")))
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	installEgress(cfg.allow)
	settings, err := loadSettingsStore(os.Getenv)
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}

	var socket []string
	for s, c := range cfg.schemes {
		if c == classSocket {
			socket = append(socket, s)
		}
	}
	slog.Info("starting", "version", version, "listen", cfg.listen, "apprise_go", appriseGoVersion, "apprise", appriseVersion,
		"schemes", len(cfg.schemes), "socket_schemes", strings.Join(socket, ","),
		"allow_cidrs", len(cfg.allow), "smtp_default", cfg.smtp.configured(), "smtp_runtime", settings != nil)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	s := newServer(cfg)
	if settings != nil {
		s.settings = settings
		go settings.watch(ctx)
	}

	srv := &http.Server{
		Addr:              cfg.listen,
		Handler:           s.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		// Targets are sent one after another, each bounded by apprise-go's
		// and the transport's timeouts.
		WriteTimeout:   5 * time.Minute,
		IdleTimeout:    60 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}

	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("serve", "err", err)
		os.Exit(1)
	}
	slog.Info("stopped")
}

type server struct {
	cfg config
	// send serializes deliveries: apprise-go keeps each send's HTTP options in
	// package state, swapped in and out around the send, so two at once could
	// run under each other's timeouts. Notification volume makes this cheap.
	send sync.Mutex
	// settings is the runtime SMTP store, nil when not configured.
	settings *settingsStore
	// deliver is apprise.Send, replaceable in tests.
	deliver func(url, body string, opts ...apprise.Option) error
	// sendOAuth2 sends to an XOAUTH2 server, which apprise-go cannot.
	sendOAuth2 func(c *smtpConfig, to, subject, body, format string) error
}

func newServer(cfg config) *server {
	return &server{cfg: cfg, sendOAuth2: sendOAuth2, deliver: func(u, body string, opts ...apprise.Option) error {
		return apprise.Send([]string{u}, body, opts...)
	}}
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.Handle("GET /schemes", s.auth(http.HandlerFunc(s.handleSchemes)))
	mux.Handle("POST /notify", s.auth(http.HandlerFunc(s.handleNotify)))
	mux.Handle("POST /webhook", s.auth(http.HandlerFunc(s.handleWebhook)))
	mux.Handle("GET /email", s.auth(http.HandlerFunc(s.handleEmailSettings)))
	mux.Handle("POST /email", s.auth(http.HandlerFunc(s.handleEmail)))
	mux.Handle("PUT /email/settings", s.admin(http.HandlerFunc(s.handlePutEmailSettings)))
	mux.Handle("DELETE /email/settings", s.admin(http.HandlerFunc(s.handleDeleteEmailSettings)))
	return mux
}

func (s *server) auth(next http.Handler) http.Handler {
	want := []byte("Bearer " + s.cfg.token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(got, want) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// admin guards settings changes: APPRISE_ADMIN_TOKEN when set, so a service
// that only sends cannot repoint the cluster's mail; otherwise the token.
func (s *server) admin(next http.Handler) http.Handler {
	if s.cfg.adminToken == "" {
		return s.auth(next)
	}
	want := []byte("Bearer " + s.cfg.adminToken)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) handleSchemes(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"apprise_go": appriseGoVersion,
		"apprise":    appriseVersion,
		"schemes":    sortedSchemes(s.cfg.schemes),
	})
}

type notifyRequest struct {
	URLs   []string `json:"urls"`
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	Type   string   `json:"type"`
	Format string   `json:"format"`
}

type targetResult struct {
	Scheme string `json:"scheme"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

type notifyResponse struct {
	Sent    int            `json:"sent"`
	Failed  int            `json:"failed"`
	Results []targetResult `json:"results"`
}

func (s *server) handleNotify(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	// Unknown fields are refused rather than ignored: attachments in
	// particular are fetched by URL, which this server does not allow.
	dec.DisallowUnknownFields()
	var req notifyRequest
	if err := dec.Decode(&req); err != nil {
		badRequest(w, "invalid request: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Body) == "" {
		badRequest(w, "body is required")
		return
	}
	if len(req.URLs) == 0 {
		badRequest(w, "urls is required")
		return
	}
	if len(req.URLs) > s.cfg.maxTargets {
		badRequest(w, fmt.Sprintf("at most %d urls per request", s.cfg.maxTargets))
		return
	}
	opts := []apprise.Option{apprise.WithTitle(req.Title)}
	if req.Type != "" {
		t, ok := apprise.ParseNotifyType(req.Type)
		if !ok {
			badRequest(w, fmt.Sprintf("type %q: want info, success, warning or failure", req.Type))
			return
		}
		opts = append(opts, apprise.WithNotifyType(t))
	}
	switch req.Format {
	case "":
	case "text", "markdown", "html":
		opts = append(opts, apprise.WithInputFormat(req.Format))
	default:
		badRequest(w, fmt.Sprintf("format %q: want text, markdown or html", req.Format))
		return
	}

	// Every URL is checked before anything is sent, so a bad request sends
	// nothing rather than part of a notification.
	for i, u := range req.URLs {
		scheme := schemeOf(u)
		if _, ok := s.cfg.schemes[scheme]; !ok {
			badRequest(w, fmt.Sprintf("urls[%d]: scheme %q is not enabled", i, scheme))
			return
		}
		if err := apprise.New().Add(u); err != nil {
			badRequest(w, fmt.Sprintf("urls[%d]: %s", i, redact(err, u)))
			return
		}
	}

	s.send.Lock()
	defer s.send.Unlock()
	resp := notifyResponse{Results: make([]targetResult, len(req.URLs))}
	for i, u := range req.URLs {
		res := targetResult{Scheme: schemeOf(u), OK: true}
		if err := s.deliver(u, req.Body, opts...); err != nil {
			res.OK, res.Error = false, redact(err, u)
			resp.Failed++
		} else {
			resp.Sent++
		}
		resp.Results[i] = res
	}

	status := http.StatusOK
	if resp.Failed > 0 {
		status = http.StatusBadGateway
	}
	attrs := []any{"targets", len(req.URLs), "sent", resp.Sent, "failed", resp.Failed}
	if resp.Failed > 0 {
		for i, res := range resp.Results {
			if !res.OK {
				attrs = append(attrs, fmt.Sprintf("error.%d", i), res.Scheme+": "+res.Error)
			}
		}
		slog.Warn("notify", attrs...)
	} else {
		slog.Info("notify", attrs...)
	}
	writeJSON(w, status, resp)
}

// urlRE matches anything URL-shaped in an error message: scheme, optional
// userinfo, host, then path and query.
var urlRE = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)(?:[^/\s"'@]*@)?([^/\s"'?#]*)[^\s"']*`)

// redact makes an error safe to return and log. Apprise URLs carry their
// credentials (webhook tokens in the path, passwords in userinfo), and both
// apprise-go's errors and net/http's *url.Error can quote a URL whole. Every
// URL is cut to scheme and host, and the target URL is removed outright in
// case some part of it appears in a form the pattern does not catch.
func redact(err error, target string) string {
	msg := err.Error()
	var ue *url.Error
	if errors.As(err, &ue) && ue.URL != "" {
		msg = strings.ReplaceAll(msg, ue.URL, "<url>")
	}
	if target != "" {
		msg = strings.ReplaceAll(msg, target, "<url>")
	}
	return urlRE.ReplaceAllString(msg, "$1$2/…")
}

func badRequest(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
