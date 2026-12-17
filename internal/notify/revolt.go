package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// Revolt is now Stoat (upstream 2.4.0): stoat:// and revolt:// both name it,
// the cloud API moved to api.stoat.chat, and a self-hosted (private) server
// is reachable at <host>[:port]<path>, path defaulting to /api/.
const stoatCloudURL = "https://api.stoat.chat/"

var stoatCloudHost = regexp.MustCompile(`(?i)(^|\.)(revolt|stoat)\.chat$`)

type RevoltTarget struct {
	deliveryTracker
	botToken string
	targets  []string
	iconURL  string
	link     string
	format   string
	apiURL   string
}

func NewRevoltTarget(target *ParsedURL) (*RevoltTarget, error) {
	entries := splitPath(target.Path)
	mode := strings.ToLower(strings.TrimSpace(target.Query["mode"]))
	if mode == "" {
		mode = "cloud"
		if len(entries) > 1 && isValidHostname(target.Host) {
			mode = "private"
		}
	}
	if mode != "cloud" && mode != "private" {
		return nil, fmt.Errorf("invalid Stoat mode %q", mode)
	}

	host := target.Host
	var botToken string
	if mode == "private" {
		if len(entries) > 0 {
			botToken, entries = entries[0], entries[1:]
		}
	} else {
		botToken, host = target.Host, ""
	}
	if raw, ok := target.Query["bot_token"]; ok {
		botToken = raw
	}
	botToken = strings.TrimSpace(botToken)
	if botToken == "" {
		return nil, fmt.Errorf("missing bot token")
	}

	if mode == "private" && host == "" {
		return nil, fmt.Errorf("a self-hosted (private) Stoat server requires a host")
	}
	if mode == "private" && stoatCloudHost.MatchString(host) {
		mode = "cloud"
	}
	apiURL := stoatCloudURL
	if mode == "private" {
		path := strings.TrimSpace(target.Query["path"])
		if path == "" {
			path = "/api/"
		}
		path = "/" + strings.Trim(path, "/")
		if !strings.HasSuffix(path, "/") {
			path += "/"
		}
		scheme := "http"
		if strings.HasSuffix(strings.ToLower(target.Scheme), "s") {
			scheme = "https"
		}
		port := ""
		if target.HasPort {
			port = fmt.Sprintf(":%d", target.Port)
		}
		apiURL = fmt.Sprintf("%s://%s%s%s", scheme, host, port, path)
	}

	targets := entries
	if toValue, ok := target.Query["to"]; ok && strings.TrimSpace(toValue) != "" {
		targets = append(targets, parseDelimitedList(toValue)...)
	}
	if raw, ok := target.Query["channel"]; ok {
		targets = append(targets, parseDelimitedList(raw)...)
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("missing targets")
	}

	format := normalizeNotifyFormat(targetNotifyFormat(target))
	if format == "" {
		format = "markdown"
	}

	return &RevoltTarget{
		botToken: botToken,
		targets:  targets,
		iconURL:  strings.TrimSpace(target.Query["icon_url"]),
		link:     strings.TrimSpace(target.Query["url"]),
		format:   format,
		apiURL:   apiURL,
	}, nil
}

// Send posts to every channel, carrying on past a failed one (upstream's
// has_error), and skips channels already delivered on a retry.
func (r *RevoltTarget) Send(body, title string, notifyType NotifyType) error {
	var outcome sendOutcome
	for _, channel := range r.targets {
		if r.isDelivered(channel) {
			continue
		}
		spec, err := r.requestFor(body, title, notifyType, channel)
		if err == nil {
			err = sendStatusIn(spec, http.StatusOK, http.StatusNoContent)
		}
		outcome.record(err)
		if err == nil {
			r.markDelivered(channel)
		}
	}
	return outcome.err()
}

func (r *RevoltTarget) BuildRequest(body, title string, notifyType NotifyType) (RequestSpec, error) {
	if len(r.targets) == 0 {
		return RequestSpec{}, fmt.Errorf("missing targets")
	}
	return r.requestFor(body, title, notifyType, r.targets[0])
}

func (r *RevoltTarget) requestFor(body, title string, notifyType NotifyType, channel string) (RequestSpec, error) {
	iconURL := r.iconURL
	if iconURL == "" {
		iconURL = appriseImageURL(notifyType, "256x256")
	}

	content := body
	if strings.TrimSpace(title) != "" {
		content = title + "\n" + body
	}
	payload := map[string]any{
		"content": content,
	}
	if r.format == "markdown" {
		embed := map[string]any{
			"title":       nil,
			"description": body,
			"colour":      appriseColor(notifyType),
			"replies":     nil,
		}
		if strings.TrimSpace(title) != "" {
			if len(title) > 100 {
				title = title[:100]
			}
			embed["title"] = title
		}
		if iconURL != "" {
			embed["icon_url"] = iconURL
		}
		if r.link != "" {
			embed["url"] = r.link
		}
		payload = map[string]any{
			"embeds": []any{embed},
		}
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return RequestSpec{}, err
	}

	return RequestSpec{
		Method: "POST",
		URL:    fmt.Sprintf("%schannels/%s/messages", r.apiURL, channel),
		Headers: map[string]string{
			"User-Agent":   "Apprise",
			"Accept":       "application/json; charset=utf-8",
			"Content-Type": "application/json; charset=utf-8",
			"X-Bot-Token":  r.botToken,
		},
		Body: string(data),
	}, nil
}

func init() {
	RegisterSchemaEntryOrdered(3, SchemaEntry{
		"attachment_support": false,
		"category":           "native",
		"details": map[string]any{
			"args": map[string]any{
				"bot_token": map[string]any{
					"alias_of": "bot_token",
				},
				"channel": map[string]any{
					"alias_of": "targets",
					"delim":    []any{",", " "},
				},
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
					"supported": []any{"text"},
					"type":      "choice:string",
					"values":    []any{"html", "markdown", "text"},
				},
				"icon_url": map[string]any{
					"map_to":   "icon_url",
					"name":     "Icon URL",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"mode": map[string]any{
					"default":  "cloud",
					"map_to":   "mode",
					"name":     "Mode",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"cloud", "private"},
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
				"path": map[string]any{
					"default":  "/api/",
					"map_to":   "fullpath",
					"name":     "Path",
					"private":  false,
					"required": false,
					"type":     "string",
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
				"to": map[string]any{
					"alias_of": "targets",
					"delim":    []any{",", " "},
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
					"map_to":   "link",
					"name":     "Embed URL",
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
			"templates": []any{"{schema}://{bot_token}/{targets}", "{schema}://{host}/{bot_token}/{targets}", "{schema}://{host}:{port}/{bot_token}/{targets}"},
			"tokens": map[string]any{
				"bot_token": map[string]any{
					"map_to":   "bot_token",
					"name":     "Bot Token",
					"private":  true,
					"required": true,
					"type":     "string",
				},
				"host": map[string]any{
					"map_to":   "host",
					"name":     "Hostname",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"port": map[string]any{
					"map_to":   "port",
					"max":      65535,
					"min":      1,
					"name":     "Port",
					"private":  false,
					"required": false,
					"type":     "int",
				},
				"schema": map[string]any{
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []any{"revolt", "revolts", "stoat", "stoats"},
				},
				"target_channel": map[string]any{
					"map_to":   "targets",
					"name":     "Channel ID",
					"private":  true,
					"regex":    []any{"^[a-z0-9_-]+$", "i"},
					"required": true,
					"type":     "string",
				},
				"targets": map[string]any{
					"delim":    []any{"/"},
					"group":    []any{"target_channel"},
					"map_to":   "targets",
					"name":     "Targets",
					"private":  false,
					"required": true,
					"type":     "list:string",
				},
			},
		},
		"enabled":   true,
		"protocols": []string{"stoat", "revolt"},
		"requirements": map[string]any{
			"details":              "",
			"packages_recommended": []any{},
			"packages_required":    []any{},
		},
		"secure_protocols": []string{"stoats", "revolts"},
		"service_name":     "Revolt",
		"service_url":      "https://revolt.chat/",
		"setup_url":        "https://appriseit.com/services/revolt/",
	})
}
