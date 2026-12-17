package notify

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/crypto/hkdf"
)

const pushwardURL = "https://api.pushward.app/notifications"

// pushwardAPIKey matches the key format the service issues.
var pushwardAPIKey = regexp.MustCompile(`(?i)^hlk_[A-Za-z0-9]+$`)

// pushwardEncryptionKey is the hex form of a 256-bit end-to-end key.
var pushwardEncryptionKey = regexp.MustCompile(`^[0-9a-f]{64}$`)

// pushwardLevels are the delivery levels, longest-prefix matched so short
// forms such as "crit" resolve.
var pushwardLevels = []string{"passive", "active", "time-sensitive", "critical"}

// pushwardDefaultLevels maps a notification type onto its level. Critical is
// never a default: it bypasses the device's silent mode and must be opted into.
var pushwardDefaultLevels = map[NotifyType]string{
	NotifyInfo:    "active",
	NotifySuccess: "active",
	NotifyWarning: "time-sensitive",
	NotifyFailure: "time-sensitive",
}

// An encrypted envelope may not exceed 3072 characters; the plaintext is
// padded to a multiple of 64 bytes only while the padded form still fits.
const (
	pushwardEnvelopeMax  = 3072
	pushwardPlaintextMax = (pushwardEnvelopeMax-13)*3/4 - 28
)

type PushWardTarget struct {
	apikey     string
	level      string
	levelMap   map[NotifyType]string
	volume     *float64
	ack        bool
	repeat     int
	expire     int
	url        string
	subtitle   string
	threadID   string
	collapseID string
	snooze     []int
	key        string
	e2ee       bool
}

// resolvePushWardLevel matches a full or abbreviated level name.
func resolvePushWardLevel(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return ""
	}
	for _, level := range pushwardLevels {
		if strings.HasPrefix(level, value) {
			return level
		}
	}
	return ""
}

func NewPushWardTarget(target *ParsedURL) (*PushWardTarget, error) {
	apikey := strings.TrimSpace(target.Query["apikey"])
	if apikey == "" {
		apikey = strings.TrimSpace(target.Host)
	}
	if !pushwardAPIKey.MatchString(apikey) {
		return nil, fmt.Errorf("invalid api key")
	}

	result := &PushWardTarget{apikey: apikey, levelMap: map[NotifyType]string{}, repeat: 60, expire: 3600, e2ee: true}
	if raw := target.Query["level"]; raw != "" {
		if result.level = resolvePushWardLevel(raw); result.level == "" {
			return nil, fmt.Errorf("invalid PushWard level %q", raw)
		}
	}
	for notifyType, level := range pushwardDefaultLevels {
		result.levelMap[notifyType] = level
		// Each type's level is overridable, as in ?failure=critical.
		if raw := target.Query[string(notifyType)]; raw != "" {
			override := resolvePushWardLevel(raw)
			if override == "" {
				return nil, fmt.Errorf("invalid PushWard level %q", raw)
			}
			result.levelMap[notifyType] = override
		}
	}

	if raw := strings.TrimSpace(target.Query["volume"]); raw != "" {
		volume, err := strconv.ParseFloat(raw, 64)
		if err != nil || volume < 0 || volume > 1 {
			return nil, fmt.Errorf("invalid PushWard volume %q", raw)
		}
		result.volume = &volume
	}

	if raw := target.Query["ack"]; raw != "" {
		result.ack = parseBool(raw, false)
	}
	var err error
	if result.repeat, err = pushwardBoundedInt(target.Query["repeat"], result.repeat, 30, 3600, "repeat"); err != nil {
		return nil, err
	}
	if result.expire, err = pushwardBoundedInt(target.Query["expire"], result.expire, 60, 10800, "expire"); err != nil {
		return nil, err
	}

	for _, field := range []struct {
		value *string
		raw   string
		max   int
		name  string
	}{
		{&result.url, target.Query["url"], 2048, "url"},
		{&result.subtitle, target.Query["subtitle"], 256, "subtitle"},
		{&result.threadID, target.Query["thread"], 128, "thread"},
		{&result.collapseID, target.Query["collapse"], 64, "collapse"},
	} {
		if len([]rune(field.raw)) > field.max {
			return nil, fmt.Errorf("a PushWard %s cannot exceed %d characters", field.name, field.max)
		}
		*field.value = field.raw
	}

	if raw := target.Query["snooze"]; raw != "" {
		seen := map[int]bool{}
		for _, entry := range parseDelimitedListUnsorted(raw) {
			value, err := strconv.Atoi(strings.TrimSpace(entry))
			if err != nil || value < 1 || value > 1440 || seen[value] {
				return nil, fmt.Errorf("invalid PushWard snooze %q", raw)
			}
			seen[value] = true
			result.snooze = append(result.snooze, value)
		}
		if len(result.snooze) < 1 || len(result.snooze) > 3 {
			return nil, fmt.Errorf("invalid PushWard snooze %q", raw)
		}
	}
	if result.ack && len(result.snooze) > 0 {
		return nil, fmt.Errorf("a PushWard notification cannot combine ack with snooze")
	}

	if raw, ok := target.Query["key"]; ok {
		key := strings.ToLower(strings.Join(strings.Fields(raw), ""))
		if !pushwardEncryptionKey.MatchString(key) {
			return nil, fmt.Errorf("invalid PushWard encryption key")
		}
		result.key = key
	}
	if raw := target.Query["e2ee"]; raw != "" {
		result.e2ee = parseBool(raw, true)
		if result.e2ee && result.key == "" {
			return nil, fmt.Errorf("PushWard e2ee requires an encryption key")
		}
	}

	return result, nil
}

func pushwardBoundedInt(raw string, fallback, min, max int, name string) (int, error) {
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < min || value > max {
		return 0, fmt.Errorf("invalid PushWard %s %q", name, raw)
	}
	return value, nil
}

// parseDelimitedListUnsorted splits on commas and whitespace, keeping order,
// as upstream's parse_list(sort=False).
func parseDelimitedListUnsorted(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
}

func (p *PushWardTarget) BuildRequest(body, title string, notifyType NotifyType) (RequestSpec, error) {
	level := p.level
	if level == "" {
		level = p.levelMap[notifyType]
	}
	if title == "" {
		title = appriseAppDesc
	}

	payload := map[string]any{
		"title":               title,
		"body":                body,
		"level":               level,
		"source":              "apprise",
		"source_display_name": "Apprise",
	}
	// Upstream always attaches the themed icon; there is no image toggle.
	if icon := appriseImageURL(notifyType, "128x128"); icon != "" {
		payload["icon_url"] = icon
	}
	// Volume only applies to a critical alert.
	if level == "critical" && p.volume != nil {
		payload["volume"] = *p.volume
	}
	if p.ack && level != "passive" {
		payload["acknowledge"] = map[string]any{"repeat_seconds": p.repeat, "expire_seconds": p.expire}
	}
	for key, value := range map[string]string{"url": p.url, "subtitle": p.subtitle, "thread_id": p.threadID, "collapse_id": p.collapseID} {
		if value != "" {
			payload[key] = value
		}
	}
	if len(p.snooze) > 0 {
		payload["snooze"] = p.snooze
	}
	if p.key != "" && p.e2ee {
		envelope, err := p.encrypt(payload)
		if err != nil {
			return RequestSpec{}, err
		}
		if len(envelope) > pushwardEnvelopeMax {
			return RequestSpec{}, fmt.Errorf("the PushWard notification is too long to encrypt")
		}
		payload["encrypted"] = envelope
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return RequestSpec{}, err
	}

	return RequestSpec{
		Method: "POST",
		URL:    pushwardURL,
		Headers: map[string]string{
			"User-Agent":    "Apprise",
			"Accept":        "*/*",
			"Content-Type":  "application/json; charset=utf-8",
			"Authorization": "Bearer " + p.apikey,
		},
		Body: string(data),
	}, nil
}

// encrypt moves the readable fields out of payload into a pw1 envelope:
// AES-256-GCM under a key HKDF-derived from the shared key, the key id
// authenticated as associated data, as upstream's _encrypt_payload.
func (p *PushWardTarget) encrypt(payload map[string]any) (string, error) {
	var plain bytes.Buffer
	plain.WriteString("{")
	first := true
	for _, field := range []string{"title", "subtitle", "body", "url"} {
		value, ok := payload[field]
		if !ok {
			continue
		}
		delete(payload, field)
		var encoded bytes.Buffer
		enc := json.NewEncoder(&encoded)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(value); err != nil {
			return "", err
		}
		if !first {
			plain.WriteString(",")
		}
		first = false
		fmt.Fprintf(&plain, "%q:%s", field, bytes.TrimRight(encoded.Bytes(), "\n"))
		if field == "title" || field == "body" {
			if s, _ := value.(string); s == "" {
				return "", fmt.Errorf("a title and a body are required to encrypt")
			}
		}
	}
	plain.WriteString("}")
	plaintext := plain.Bytes()
	if pad := (64 - len(plaintext)%64) % 64; len(plaintext)+pad <= pushwardPlaintextMax {
		plaintext = append(plaintext, bytes.Repeat([]byte(" "), pad)...)
	}

	key, err := hex.DecodeString(p.key)
	if err != nil {
		return "", err
	}
	derive := func(info string, n int) ([]byte, error) {
		out := make([]byte, n)
		_, err := io.ReadFull(hkdf.New(sha256.New, key, nil, []byte(info)), out)
		return out, err
	}
	kidBytes, err := derive("pushward/e2e/v1/kid", 4)
	if err != nil {
		return "", err
	}
	encKey, err := derive("pushward/e2e/v1/enc", 32)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	kid := hex.EncodeToString(kidBytes)
	sealed := gcm.Seal(nil, nonce, plaintext, []byte("pw1."+kid))
	return "pw1." + kid + "." + base64.RawURLEncoding.EncodeToString(append(nonce, sealed...)), nil
}

func (p *PushWardTarget) Send(body, title string, notifyType NotifyType) error {
	spec, err := p.BuildRequest(body, title, notifyType)
	if err != nil {
		return err
	}
	req, err := spec.HTTPRequest()
	if err != nil {
		return err
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// 200 and 201 are both success (upstream 2.4.0)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return &HTTPStatusError{StatusCode: resp.StatusCode}
	}
	return nil
}

func init() {
	RegisterSchemaEntryOrdered(148, SchemaEntry{
		"attachment_support": false,
		"category":           "native",
		"details": map[string]any{
			"args": map[string]any{
				"ack": map[string]any{
					"default":  false,
					"map_to":   "ack",
					"name":     "Acknowledge",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"apikey": map[string]any{
					"alias_of": "apikey",
				},
				"collapse": map[string]any{
					"map_to":   "collapse_id",
					"name":     "Collapse ID",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"cto": map[string]any{
					"default":  4.0,
					"map_to":   "cto",
					"name":     "Socket Connect Timeout",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"e2ee": map[string]any{
					"default":  true,
					"map_to":   "e2ee",
					"name":     "E2EE",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"emojis": map[string]any{
					"default":  false,
					"map_to":   "emojis",
					"name":     "Interpret Emojis",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"expire": map[string]any{
					"default":  3600,
					"map_to":   "expire",
					"max":      10800,
					"min":      60,
					"name":     "Expire",
					"private":  false,
					"required": false,
					"type":     "int",
				},
				"failure": map[string]any{
					"default":  "time-sensitive",
					"map_to":   "failure",
					"name":     "Failure Level",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"passive", "active", "time-sensitive", "critical"},
				},
				"format": map[string]any{
					"default":   "text",
					"map_to":    "format",
					"name":      "Notify Format",
					"private":   false,
					"required":  false,
					"supported": []any{"text"},
					"type":      "choice:string",
					"values":    []any{"html", "markdown", "text"},
				},
				"info": map[string]any{
					"default":  "active",
					"map_to":   "info",
					"name":     "Info Level",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"passive", "active", "time-sensitive", "critical"},
				},
				"key": map[string]any{
					"map_to":   "encryption_key",
					"name":     "Encryption Key",
					"private":  true,
					"required": false,
					"type":     "string",
				},
				"level": map[string]any{
					"map_to":   "level",
					"name":     "Level",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"passive", "active", "time-sensitive", "critical"},
				},
				"optional": map[string]any{
					"default":  false,
					"map_to":   "optional",
					"name":     "Optional Service",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"overflow": map[string]any{
					"default":  "upstream",
					"map_to":   "overflow",
					"name":     "Overflow Mode",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"split", "truncate", "upstream"},
				},
				"redirect": map[string]any{
					"default":  true,
					"map_to":   "redirect",
					"name":     "Follow Redirects",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"repeat": map[string]any{
					"default":  60,
					"map_to":   "repeat",
					"max":      3600,
					"min":      30,
					"name":     "Repeat Interval",
					"private":  false,
					"required": false,
					"type":     "int",
				},
				"retry": map[string]any{
					"default":  0,
					"map_to":   "retry",
					"max":      10,
					"min":      0,
					"name":     "Service Retry",
					"private":  false,
					"required": false,
					"type":     "int",
				},
				"rto": map[string]any{
					"default":  4.0,
					"map_to":   "rto",
					"name":     "Socket Read Timeout",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"snooze": map[string]any{
					"delim":    []any{",", " "},
					"group":    []any{},
					"map_to":   "snooze",
					"name":     "Snooze",
					"private":  false,
					"required": false,
					"type":     "list:int",
				},
				"store": map[string]any{
					"default":  true,
					"map_to":   "store",
					"name":     "Persistent Storage",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"subtitle": map[string]any{
					"map_to":   "subtitle",
					"name":     "Subtitle",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"success": map[string]any{
					"default":  "active",
					"map_to":   "success",
					"name":     "Success Level",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"passive", "active", "time-sensitive", "critical"},
				},
				"thread": map[string]any{
					"map_to":   "thread_id",
					"name":     "Thread ID",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"tz": map[string]any{
					"default":  nil,
					"map_to":   "tz",
					"name":     "Timezone",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"url": map[string]any{
					"map_to":   "supplemental_url",
					"name":     "URL",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"verify": map[string]any{
					"default":  true,
					"map_to":   "verify",
					"name":     "Verify SSL",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"volume": map[string]any{
					"map_to":   "volume",
					"max":      1.0,
					"min":      0.0,
					"name":     "Volume",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"wait": map[string]any{
					"default":  0.0,
					"map_to":   "wait",
					"max":      20.0,
					"min":      0.0,
					"name":     "Inter-Retry Wait",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"warning": map[string]any{
					"default":  "time-sensitive",
					"map_to":   "warning",
					"name":     "Warning Level",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"passive", "active", "time-sensitive", "critical"},
				},
			},
			"kwargs":    map[string]any{},
			"templates": []any{"{schema}://{apikey}"},
			"tokens": map[string]any{
				"apikey": map[string]any{
					"map_to":   "apikey",
					"name":     "Integration Key",
					"private":  true,
					"regex":    []any{"^hlk_[A-Za-z0-9]+$", "i"},
					"required": true,
					"type":     "string",
				},
				"schema": map[string]any{
					"default":  "pushward",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []any{"pushward"},
				},
			},
		},
		"enabled": true,
		"requirements": map[string]any{
			"details":              "",
			"packages_recommended": []any{"cryptography"},
			"packages_required":    []any{},
		},
		"protocols":        nil,
		"secure_protocols": []string{"pushward"},
		"service_name":     "PushWard",
		"service_url":      "https://pushward.app/",
		"setup_url":        "https://appriseit.com/services/pushward/",
	})
}
