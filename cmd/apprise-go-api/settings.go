package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Runtime SMTP settings: the custom server the admin portal sets, kept in
// Consul KV so every instance sees one value and a restart keeps it. Each
// instance follows the key with blocking queries, so an update applies
// everywhere within moments.
//
// The password is sealed (AES-256-GCM) with a key from the job's Nomad
// variable before it reaches Consul, so the KV store -- readable more widely
// than a Nomad variable -- never holds it in the clear.
//
// Consul is on the private network, so this client has its own transport:
// the egress filter, which refuses private addresses, is for notification
// targets only.

const defaultSettingsKey = "apprise-go-api/smtp"

// storedSMTP is the KV value. The password is sealed, bound to the key name.
type storedSMTP struct {
	smtpConfig
	SealedPassword string    `json:"sealed_password,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type settingsStore struct {
	consul  string // base URL
	token   string
	key     string
	aead    cipher.AEAD
	client  *http.Client
	mu      sync.RWMutex
	value   *smtpConfig // nil: no custom server
	loaded  bool
	lastIdx uint64
}

// loadSettingsStore is nil when runtime settings are not configured; both
// the Consul address and the sealing key are needed.
func loadSettingsStore(getenv func(string) string) (*settingsStore, error) {
	addr := strings.TrimRight(getenv("APPRISE_CONSUL_ADDR"), "/")
	secret := getenv("APPRISE_SETTINGS_KEY")
	if f := getenv("APPRISE_SETTINGS_KEY_FILE"); f != "" {
		raw, err := os.ReadFile(f) // #nosec G304 -- an *_FILE path the operator sets, read once at startup
		if err != nil {
			return nil, fmt.Errorf("APPRISE_SETTINGS_KEY_FILE: %w", err)
		}
		secret = strings.TrimSpace(string(raw))
	}
	if addr == "" && secret == "" {
		return nil, nil
	}
	if addr == "" || secret == "" {
		return nil, errors.New("runtime SMTP settings need both APPRISE_CONSUL_ADDR and APPRISE_SETTINGS_KEY")
	}
	if len(secret) < 32 {
		return nil, errors.New("APPRISE_SETTINGS_KEY must be at least 32 characters")
	}
	if !strings.Contains(addr, "://") {
		addr = "http://" + addr
	}
	if u, err := url.Parse(addr); err != nil || u.Host == "" {
		return nil, fmt.Errorf("APPRISE_CONSUL_ADDR: %q is not a URL", addr)
	}
	token := getenv("APPRISE_CONSUL_TOKEN")
	if f := getenv("APPRISE_CONSUL_TOKEN_FILE"); f != "" {
		raw, err := os.ReadFile(f) // #nosec G304 -- an *_FILE path the operator sets, read once at startup
		if err != nil {
			return nil, fmt.Errorf("APPRISE_CONSUL_TOKEN_FILE: %w", err)
		}
		token = strings.TrimSpace(string(raw))
	}
	key := strings.Trim(getenv("APPRISE_CONSUL_KEY"), "/")
	if key == "" {
		key = defaultSettingsKey
	}
	sum := sha256.Sum256([]byte(secret))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &settingsStore{
		consul: addr,
		token:  token,
		key:    key,
		aead:   aead,
		client: &http.Client{Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			ResponseHeaderTimeout: 6 * time.Minute, // longer than a blocking query's wait
			MaxIdleConns:          4,
			IdleConnTimeout:       90 * time.Second,
		}},
	}, nil
}

func (s *settingsStore) current() *smtpConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.value == nil {
		return nil
	}
	c := *s.value
	return &c
}

func (s *settingsStore) set(c *smtpConfig, idx uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.value, s.loaded = c, true
	if idx > 0 {
		s.lastIdx = idx
	}
}

func (s *settingsStore) seal(plain string) (string, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := s.aead.Seal(nonce, nonce, []byte(plain), []byte(s.key))
	return base64.StdEncoding.EncodeToString(out), nil
}

func (s *settingsStore) open(sealed string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil || len(raw) < s.aead.NonceSize() {
		return "", errors.New("sealed password is malformed")
	}
	n := s.aead.NonceSize()
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], []byte(s.key))
	if err != nil {
		return "", errors.New("sealed password does not open with APPRISE_SETTINGS_KEY")
	}
	return string(plain), nil
}

func (s *settingsStore) decode(raw []byte) (*smtpConfig, error) {
	var st storedSMTP
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("stored settings: %w", err)
	}
	c := st.smtpConfig
	if st.SealedPassword != "" {
		p, err := s.open(st.SealedPassword)
		if err != nil {
			return nil, err
		}
		c.Password = p
	}
	if err := c.normalise(); err != nil {
		return nil, fmt.Errorf("stored settings: %w", err)
	}
	return &c, nil
}

func (s *settingsStore) kvURL(query url.Values) string {
	u := s.consul + "/v1/kv/" + s.key
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	return u
}

func (s *settingsStore) do(ctx context.Context, method, u string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if s.token != "" {
		req.Header.Set("X-Consul-Token", s.token)
	}
	return s.client.Do(req)
}

// fetch reads the key, blocking until it changes past index when index > 0.
// It returns the value (nil when absent) and the new index.
func (s *settingsStore) fetch(ctx context.Context, index uint64) (*smtpConfig, uint64, error) {
	q := url.Values{}
	if index > 0 {
		q.Set("index", strconv.FormatUint(index, 10))
		q.Set("wait", "5m")
	}
	res, err := s.do(ctx, http.MethodGet, s.kvURL(q), nil)
	if err != nil {
		return nil, index, err
	}
	defer res.Body.Close()
	idx, _ := strconv.ParseUint(res.Header.Get("X-Consul-Index"), 10, 64)
	switch res.StatusCode {
	case http.StatusNotFound:
		return nil, idx, nil
	case http.StatusOK:
	default:
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return nil, index, fmt.Errorf("consul: HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(b)))
	}
	var entries []struct{ Value string }
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&entries); err != nil {
		return nil, index, fmt.Errorf("consul: %w", err)
	}
	if len(entries) == 0 || entries[0].Value == "" {
		return nil, idx, nil
	}
	raw, err := base64.StdEncoding.DecodeString(entries[0].Value)
	if err != nil {
		return nil, index, fmt.Errorf("consul: %w", err)
	}
	c, err := s.decode(raw)
	return c, idx, err
}

func (s *settingsStore) put(ctx context.Context, c *smtpConfig) error {
	st := storedSMTP{smtpConfig: *c, UpdatedAt: time.Now().UTC()}
	if c.Password != "" {
		sealed, err := s.seal(c.Password)
		if err != nil {
			return err
		}
		st.SealedPassword = sealed
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	res, err := s.do(ctx, http.MethodPut, s.kvURL(nil), strings.NewReader(string(raw)))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
	if res.StatusCode != http.StatusOK || strings.TrimSpace(string(b)) != "true" {
		return fmt.Errorf("consul: HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(b)))
	}
	saved := *c
	s.set(&saved, 0)
	return nil
}

func (s *settingsStore) delete(ctx context.Context) error {
	res, err := s.do(ctx, http.MethodDelete, s.kvURL(nil), nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("consul: HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(b)))
	}
	s.set(nil, 0)
	return nil
}

// watch follows the key until ctx ends. A value that cannot be read (a bad
// sealing key, a hand-edited value) is logged and the previous one kept,
// rather than silently falling back to the default server.
func (s *settingsStore) watch(ctx context.Context) {
	var idx uint64
	backoff := time.Second
	for ctx.Err() == nil {
		c, next, err := s.fetch(ctx, idx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Warn("email settings: watch", "err", err, "retry_in", backoff.String())
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, time.Minute)
			if next > idx {
				idx = next // a bad value: wait for the next change, not a hot loop
			}
			continue
		}
		backoff = time.Second
		// Consul resets indexes on a snapshot restore; start over then.
		if next < idx {
			next = 0
		}
		if changed(s.current(), c) || !s.isLoaded() {
			if c.configured() {
				slog.Info("email settings: custom server in use", "host", c.Host, "port", c.Port, "mode", c.Mode)
			} else if s.isLoaded() {
				slog.Info("email settings: no custom server, using the default")
			}
		}
		s.set(c, next)
		idx = next
	}
}

func (s *settingsStore) isLoaded() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loaded
}

func changed(a, b *smtpConfig) bool {
	if a == nil || b == nil {
		return (a == nil) != (b == nil)
	}
	return *a != *b
}
