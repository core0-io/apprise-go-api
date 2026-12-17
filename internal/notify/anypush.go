package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/unraid/apprise-go/internal/version"
)

// anypush posts to a channel by its token (upstream 2.4.0), with one
// idempotency key per notification, kept across retries.
var (
	anypushTokenRe = regexp.MustCompile(`(?i)^[a-z2-7]{24,52}$`)
	anypushClickRe = regexp.MustCompile(`(?i)^https?://\S+$`)
	// upstream's priority aliases, in its order (parse_choice takes the first)
	anypushPriorityNames = []string{"low", "min", "normal", "default", "moderate", "high", "max", "urgent", "emergency"}
	anypushPriorities    = map[string]string{"low": "low", "min": "low", "normal": "normal", "default": "normal", "moderate": "normal", "high": "high", "max": "high", "urgent": "high", "emergency": "high"}
)

type AnypushTarget struct {
	deliveryTracker
	token, priority, click string
}

func NewAnypushTarget(target *ParsedURL) (*AnypushTarget, error) {
	token := target.Host
	if raw := target.Query["token"]; raw != "" {
		token = raw
	}
	if !anypushTokenRe.MatchString(token) {
		return nil, fmt.Errorf("invalid anypush token")
	}
	a := &AnypushTarget{token: strings.ToLower(token), priority: "normal"}
	if raw := target.Query["priority"]; raw != "" {
		match := parseChoice(raw, anypushPriorityNames)
		if match == "" {
			return nil, fmt.Errorf("invalid anypush priority %q", raw)
		}
		a.priority = anypushPriorities[match]
	}
	if raw := target.Query["url"]; raw != "" {
		if !anypushClickRe.MatchString(raw) {
			return nil, fmt.Errorf("invalid anypush url")
		}
		a.click = raw
	}
	return a, nil
}

func (a *AnypushTarget) BuildRequest(body, title string, _ NotifyType) (RequestSpec, error) {
	key := a.recall("idempotency_key")
	if key == "" {
		key = newUUIDv4()
		a.remember("idempotency_key", key)
	}
	payload := map[string]any{"message": body, "priority": a.priority}
	if title != "" {
		payload["title"] = title
	}
	if a.click != "" {
		payload["url"] = a.click
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return RequestSpec{}, err
	}
	return RequestSpec{Method: http.MethodPost, URL: "https://anypush.app/h/" + a.token, Headers: map[string]string{
		"User-Agent": "anypush-apprise/" + version.UpstreamVersion, "Content-Type": "application/json",
		"Accept": "application/json", "Idempotency-Key": key,
	}, Body: string(data)}, nil
}

func (a *AnypushTarget) Send(body, title string, notifyType NotifyType) error {
	spec, err := a.BuildRequest(body, title, notifyType)
	if err != nil {
		return err
	}
	return sendStatusIn(spec, http.StatusOK, http.StatusAccepted)
}

func init() {
	RegisterSchemaEntryOrdered(202, SchemaEntry{
		"attachment_support": false,
		"category":           "native",
		"details": map[string]any{
			"args": map[string]any{
				"cto": map[string]any{
					"default":  4.0,
					"map_to":   "cto",
					"name":     "Socket Connect Timeout",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"emojis": map[string]any{
					"default":  false,
					"map_to":   "emojis",
					"name":     "Interpret Emojis",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"format": map[string]any{
					"default":   "text",
					"map_to":    "format",
					"name":      "Notify Format",
					"private":   false,
					"required":  false,
					"supported": []string{"text"},
					"type":      "choice:string",
					"values":    []string{"html", "markdown", "text"},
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
					"values":   []string{"split", "truncate", "upstream"},
				},
				"priority": map[string]any{
					"default":  "normal",
					"map_to":   "priority",
					"name":     "Priority",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []string{"low", "normal", "high"},
				},
				"redirect": map[string]any{
					"default":  true,
					"map_to":   "redirect",
					"name":     "Follow Redirects",
					"private":  false,
					"required": false,
					"type":     "bool",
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
				"store": map[string]any{
					"default":  true,
					"map_to":   "store",
					"name":     "Persistent Storage",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"token": map[string]any{
					"alias_of": "token",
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
					"map_to":   "click",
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
			},
			"kwargs":    map[string]any{},
			"templates": []string{"{schema}://{token}"},
			"tokens": map[string]any{
				"schema": map[string]any{
					"default":  "anypush",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []string{"anypush"},
				},
				"token": map[string]any{
					"map_to":   "token",
					"name":     "Token",
					"private":  true,
					"regex":    []string{"^[a-z2-7]{24,52}$", "i"},
					"required": true,
					"type":     "string",
				},
			},
		},
		"enabled":   true,
		"protocols": nil,
		"requirements": map[string]any{
			"details":              "",
			"packages_recommended": []any{},
			"packages_required":    []any{},
		},
		"secure_protocols": []string{"anypush"},
		"service_name":     "anypush",
		"service_url":      "https://anypush.app/",
		"setup_url":        "https://appriseit.com/services/anypush/",
	})
}
