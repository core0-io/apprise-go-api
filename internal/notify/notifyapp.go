package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Notify! pushes to a device or group (upstream 2.3.0).
var notifyAppDeviceRe = regexp.MustCompile(`(?i)^[a-z0-9_-]+$`)

type NotifyAppTarget struct {
	device, token, thread string
	includeImage, urgent  bool
}

func NewNotifyAppTarget(target *ParsedURL) (*NotifyAppTarget, error) {
	n := &NotifyAppTarget{device: target.Host, includeImage: parseBoolWithDefault(target.Query["image"], true)}
	if !notifyAppDeviceRe.MatchString(n.device) {
		return nil, fmt.Errorf("invalid Notify! device")
	}
	if entries := splitPath(target.Path); len(entries) > 0 {
		n.token = entries[0]
	}
	if raw := target.Query["token"]; raw != "" {
		n.token = raw
	}
	if strings.TrimSpace(n.token) == "" {
		return nil, fmt.Errorf("a Notify! token is required")
	}
	n.thread = strings.TrimSpace(target.Query["thread"])
	if raw := target.Query["urgent"]; raw != "" {
		n.urgent = parseBool(raw, false)
	}
	return n, nil
}

func (n *NotifyAppTarget) BuildRequest(body, title string, notifyType NotifyType) (RequestSpec, error) {
	payload := map[string]any{"text": body}
	if title != "" {
		payload["title"] = title
	}
	if n.includeImage {
		payload["iconUrl"] = appriseImageURL(notifyType, "128x128")
	}
	if n.thread != "" {
		payload["groupType"] = n.thread
	}
	if n.urgent {
		payload["timeSensitive"] = true
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return RequestSpec{}, err
	}
	u := "https://push.getnotifyapp.com/notify-json/" + url.PathEscape(n.device) + "?" + url.Values{"token": {n.token}}.Encode()
	return RequestSpec{Method: http.MethodPost, URL: u, Headers: map[string]string{
		"User-Agent": "Apprise", "Content-Type": "application/json", "Accept": "application/json",
	}, Body: string(data)}, nil
}

// Send fails when the reply counts failures and no successes.
func (n *NotifyAppTarget) Send(body, title string, notifyType NotifyType) error {
	spec, err := n.BuildRequest(body, title, notifyType)
	if err != nil {
		return err
	}
	return sendJSONExpect(spec, []int{http.StatusOK}, func(reply map[string]any) error {
		failures, _ := reply["failureCount"].(float64)
		successes, _ := reply["successCount"].(float64)
		if failures != 0 && successes == 0 {
			return fmt.Errorf("notify! reported %v failures", failures)
		}
		return nil
	})
}

func init() {
	RegisterSchemaEntryOrdered(200, SchemaEntry{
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
				"image": map[string]any{
					"default":  true,
					"map_to":   "include_image",
					"name":     "Include Image",
					"private":  false,
					"required": false,
					"type":     "bool",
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
				"thread": map[string]any{
					"map_to":   "thread",
					"name":     "Thread ID",
					"private":  false,
					"required": false,
					"type":     "string",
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
				"urgent": map[string]any{
					"default":  false,
					"map_to":   "urgent",
					"name":     "Time Sensitive",
					"private":  false,
					"required": false,
					"type":     "bool",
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
			"templates": []string{"{schema}://{device}/{token}"},
			"tokens": map[string]any{
				"device": map[string]any{
					"map_to":   "device",
					"name":     "Device ID",
					"private":  true,
					"regex":    []string{"^[a-z0-9_-]+$", "i"},
					"required": true,
					"type":     "string",
				},
				"schema": map[string]any{
					"default":  "notifyapp",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []string{"notifyapp"},
				},
				"token": map[string]any{
					"map_to":   "token",
					"name":     "Token",
					"private":  true,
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
		"secure_protocols": []string{"notifyapp"},
		"service_name":     "Notify!",
		"service_url":      "https://getnotifyapp.com/",
		"setup_url":        "https://appriseit.com/services/notifyapp/",
	})
}
