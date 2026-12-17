package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// NextMsg sends to channels, or the key's default channel (upstream 2.4.0).
// Its Markdown keeps only the escapes it renders (* ~ ` \).
var (
	nextMsgKeyRe     = regexp.MustCompile(`(?i)^nextmsg_live_[0-9a-f]{48}$`)
	nextMsgChannelRe = regexp.MustCompile(`(?i)^[a-z0-9_-]{1,32}$`)
	nextMsgEscapeRe  = regexp.MustCompile("\\\\([!-/:-@\\[-`{-~])")
	nextMsgTitleRe   = regexp.MustCompile("([*~`\\\\])")
)

type NextMsgTarget struct {
	deliveryTracker
	parsed          *ParsedURL
	apikey          string
	targets         []string
	invalidChannels bool
}

func NewNextMsgTarget(target *ParsedURL) (*NextMsgTarget, error) {
	key := strings.TrimSpace(target.Host)
	if raw := target.Query["key"]; raw != "" {
		key = strings.TrimSpace(raw)
	}
	if !nextMsgKeyRe.MatchString(key) {
		return nil, fmt.Errorf("invalid NextMsg key")
	}
	n := &NextMsgTarget{parsed: target, apikey: strings.ToLower(key)}
	entries := splitPath(target.Path)
	for _, arg := range []string{"channel", "to"} {
		if raw := target.Query[arg]; raw != "" {
			entries = append(entries, raw)
		}
	}
	for _, entry := range parseListSorted(entries...) {
		if channel := strings.ToLower(entry); nextMsgChannelRe.MatchString(channel) {
			n.targets = append(n.targets, channel)
		} else {
			n.invalidChannels = true
		}
	}
	return n, nil
}

func (n *NextMsgTarget) message(body, title string) string {
	if !n.parsed.dialectApplied && n.parsed.sourceNotifyFormat != "" && targetNotifyFormat(n.parsed) == "markdown" {
		body = nextMsgEscapeRe.ReplaceAllStringFunc(body, func(m string) string {
			if strings.ContainsRune("*~`\\", rune(m[1])) {
				return m
			}
			return m[1:]
		})
	}
	if title == "" {
		return body
	}
	return "**" + nextMsgTitleRe.ReplaceAllString(title, `\$1`) + "**\n" + body
}

func (n *NextMsgTarget) requestFor(body, title, channel string) (RequestSpec, error) {
	payload := map[string]any{"message": n.message(body, title)}
	if channel != "" {
		payload["channel"] = channel
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return RequestSpec{}, err
	}
	return RequestSpec{Method: http.MethodPost, URL: "https://api.nextmsg.app/v1/send", Headers: map[string]string{
		"User-Agent": "Apprise", "Content-Type": "application/json", "Accept": "application/json",
		"Authorization": "Bearer " + n.apikey,
	}, Body: string(data)}, nil
}

func (n *NextMsgTarget) channels() []string {
	if len(n.targets) == 0 {
		return []string{""}
	}
	return n.targets
}

func (n *NextMsgTarget) BuildRequest(body, title string, _ NotifyType) (RequestSpec, error) {
	return n.requestFor(body, title, n.channels()[0])
}

func (n *NextMsgTarget) Send(body, title string, _ NotifyType) error {
	if len(n.targets) == 0 && n.invalidChannels {
		return fmt.Errorf("no valid NextMsg channels")
	}
	var outcome sendOutcome
	for _, channel := range n.channels() {
		if n.isDelivered("channel:" + channel) {
			continue
		}
		spec, err := n.requestFor(body, title, channel)
		if err == nil {
			err = sendStatusIn(spec, http.StatusOK)
		}
		outcome.record(err)
		if err == nil {
			n.markDelivered("channel:" + channel)
		}
	}
	return outcome.err()
}

func init() {
	RegisterSchemaEntryOrdered(204, SchemaEntry{
		"attachment_support": false,
		"category":           "native",
		"details": map[string]any{
			"args": map[string]any{
				"channel": map[string]any{
					"alias_of": "channel",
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
					"default":   "markdown",
					"map_to":    "format",
					"name":      "Notify Format",
					"private":   false,
					"required":  false,
					"supported": []string{"markdown"},
					"type":      "choice:string",
					"values":    []string{"html", "markdown", "text"},
				},
				"key": map[string]any{
					"alias_of": "apikey",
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
				"to": map[string]any{
					"alias_of": "targets",
					"delim":    []string{",", " "},
				},
				"tz": map[string]any{
					"default":  nil,
					"map_to":   "tz",
					"name":     "Timezone",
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
			"templates": []string{"{schema}://{apikey}", "{schema}://{apikey}/{targets}"},
			"tokens": map[string]any{
				"apikey": map[string]any{
					"map_to":   "apikey",
					"name":     "API Key",
					"private":  true,
					"regex":    []string{"^nextmsg_live_[0-9a-f]{48}$", "i"},
					"required": true,
					"type":     "string",
				},
				"channel": map[string]any{
					"map_to":   "targets",
					"name":     "Channel",
					"private":  false,
					"regex":    []string{"^[a-z0-9_-]{1,32}$", "i"},
					"required": false,
					"type":     "string",
				},
				"schema": map[string]any{
					"default":  "nextmsg",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []string{"nextmsg"},
				},
				"targets": map[string]any{
					"delim":    []string{"/"},
					"group":    []string{"channel"},
					"map_to":   "targets",
					"name":     "Targets",
					"private":  false,
					"required": false,
					"type":     "list:string",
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
		"secure_protocols": []string{"nextmsg"},
		"service_name":     "NextMsg",
		"service_url":      "https://nextmsg.app/",
		"setup_url":        "https://appriseit.com/services/nextmsg/",
	})
}
