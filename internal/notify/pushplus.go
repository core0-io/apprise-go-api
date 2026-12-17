package notify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// upstream 2.4.0: more channels, several at once (comma-separated, sent to
// batchSend), friends (@user, ten per request) beside topics, templates and
// a delivery callback. Success is code 200 in the JSON body.
const (
	pushplusURL      = "https://www.pushplus.plus/send"
	pushplusBatchURL = "https://www.pushplus.plus/batchSend"

	pushplusChannelWeChat  = "wechat"
	pushplusChannelWebhook = "webhook"
	pushplusChannelWeCom   = "cp"

	pushplusDefaultTemplate = "html"
)

var pushplusChannels = []string{"wechat", "app", "extension", "webhook", "clawbot", "cmcc", "qq", "cp", "mail", "sms", "voice"}

var pushplusTemplates = []string{"json", "cloudMonitor", "jenkins", "route", "pay"}

var pushplusFormatTemplates = map[string]string{
	"html":     "html",
	"markdown": "markdown",
	"text":     "txt",
}

var (
	pushplusTokenRe = regexp.MustCompile(`(?i)^[a-z0-9_-]{32,64}$`)
	pushplusTopicRe = regexp.MustCompile(`(?i)^[a-z0-9_-]{1,50}$`)
)

type PushplusTarget struct {
	deliveryTracker
	token       string
	topics      []string
	friends     []string
	channel     string
	option      string
	template    string
	callbackURL string
}

func NewPushplusTarget(target *ParsedURL) (*PushplusTarget, error) {
	token := target.Host
	if raw := target.Query["token"]; raw != "" {
		token = raw
	}
	if !pushplusTokenRe.MatchString(token) {
		return nil, fmt.Errorf("invalid pushplus token")
	}

	entries := splitPath(target.Path)
	for _, key := range []string{"to", "topic"} {
		if raw := target.Query[key]; raw != "" {
			entries = append(entries, parseDelimitedList(raw)...)
		}
	}
	t := &PushplusTarget{token: token}
	for _, entry := range sortedUniqueTargets(entries) {
		switch {
		case strings.HasPrefix(entry, "@"):
			if user := strings.TrimSpace(entry[1:]); pushplusTopicRe.MatchString(user) {
				t.friends = append(t.friends, user)
			}
		case strings.HasPrefix(entry, "#"):
			if topic := strings.TrimSpace(entry[1:]); pushplusTopicRe.MatchString(topic) {
				t.topics = append(t.topics, topic)
			}
		case pushplusTopicRe.MatchString(entry):
			t.topics = append(t.topics, entry)
		}
	}

	for _, key := range []string{"option", "webhook", "name"} {
		if raw := strings.TrimSpace(target.Query[key]); raw != "" {
			t.option = raw
			break
		}
	}
	rawChannel := target.Query["channel"]
	if rawChannel == "" {
		rawChannel = target.Query["mode"]
	}
	if user := strings.TrimSpace(target.User); user != "" {
		if t.option == "" {
			t.option = user
		}
		if rawChannel == "" {
			rawChannel = pushplusChannelWebhook
		}
	}

	var channels []string
	for _, raw := range parseDelimitedListUnsorted(rawChannel) {
		channel := strings.ToLower(raw)
		if channel == "wecom" {
			channel = pushplusChannelWeCom
		}
		if !containsString(pushplusChannels, channel) {
			return nil, fmt.Errorf("invalid pushplus channel %q", raw)
		}
		channels = append(channels, channel)
	}
	switch {
	case len(channels) > 0:
		t.channel = strings.Join(channels, ",")
	case strings.EqualFold(target.Scheme, "wecom"):
		t.channel = pushplusChannelWeCom
	default:
		t.channel = pushplusChannelWeChat
	}

	t.template = pushplusDefaultTemplate
	if mapped, ok := pushplusFormatTemplates[normalizeNotifyFormat(targetNotifyFormat(target))]; ok {
		t.template = mapped
	}
	if raw := strings.TrimSpace(target.Query["template"]); raw != "" {
		named := ""
		for _, candidate := range pushplusTemplates {
			if strings.EqualFold(candidate, raw) {
				named = candidate
			}
		}
		if named == "" {
			return nil, fmt.Errorf("invalid pushplus template %q", raw)
		}
		t.template = named
	}
	for _, key := range []string{"callbackurl", "callback"} {
		if raw := strings.TrimSpace(target.Query[key]); raw != "" {
			t.callbackURL = raw
		}
	}
	return t, nil
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// delivery is one request: its payload addition and its delivery key.
type pushplusDelivery struct {
	key   string
	field string
	value string
}

func (p *PushplusTarget) deliveries() []pushplusDelivery {
	var out []pushplusDelivery
	for _, topic := range p.topics {
		out = append(out, pushplusDelivery{key: topic, field: "topic", value: topic})
	}
	for i := 0; i < len(p.friends); i += 10 {
		batch := strings.Join(p.friends[i:min(i+10, len(p.friends))], ",")
		out = append(out, pushplusDelivery{key: "@" + batch, field: "to", value: batch})
	}
	if len(out) == 0 {
		out = append(out, pushplusDelivery{key: "\x00none"})
	}
	return out
}

func (p *PushplusTarget) requestFor(body, title string, d pushplusDelivery) (RequestSpec, error) {
	if title == "" {
		title = body
	}
	payload := map[string]any{
		"token":    p.token,
		"title":    title,
		"content":  body,
		"template": p.template,
		"channel":  p.channel,
	}
	if p.option != "" {
		payload["option"] = p.option
		if p.channel == pushplusChannelWebhook {
			payload["webhook"] = p.option
		}
	}
	if p.callbackURL != "" {
		payload["callbackUrl"] = p.callbackURL
	}
	if d.field != "" {
		payload[d.field] = d.value
	}
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return RequestSpec{}, err
	}
	endpoint := pushplusURL
	if strings.Contains(p.channel, ",") {
		endpoint = pushplusBatchURL
	}
	return RequestSpec{
		Method: "POST",
		URL:    endpoint,
		Headers: map[string]string{
			"User-Agent":   "Apprise",
			"Accept":       "*/*",
			"Content-Type": "application/json",
		},
		Body: strings.TrimRight(data.String(), "\n"),
	}, nil
}

func (p *PushplusTarget) BuildRequest(body, title string, _ NotifyType) (RequestSpec, error) {
	return p.requestFor(body, title, p.deliveries()[0])
}

func (p *PushplusTarget) Send(body, title string, _ NotifyType) error {
	var outcome sendOutcome
	for _, d := range p.deliveries() {
		if p.isDelivered(d.key) {
			continue
		}
		spec, err := p.requestFor(body, title, d)
		if err == nil {
			err = pushplusPost(spec)
		}
		outcome.record(err)
		if err == nil {
			p.markDelivered(d.key)
		}
	}
	return outcome.err()
}

// pushplusPost succeeds on a 200 whose JSON body reports code 200.
func pushplusPost(spec RequestSpec) error {
	req, err := spec.HTTPRequest()
	if err != nil {
		return err
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &HTTPStatusError{StatusCode: resp.StatusCode}
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var content map[string]any
	_ = json.Unmarshal(raw, &content)
	if code, ok := content["code"].(float64); !ok || code != 200 {
		return fmt.Errorf("pushplus rejected the notification (code %v)", content["code"])
	}
	return nil
}

func init() {
	RegisterSchemaEntryOrdered(69, SchemaEntry{
		"attachment_support": false,
		"category":           "native",
		"details": map[string]any{
			"args": map[string]any{
				"callback": map[string]any{
					"map_to":   "callback_url",
					"name":     "Callback URL",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"callbackurl": map[string]any{
					"alias_of": "callback",
				},
				"channel": map[string]any{
					"default":  "wechat",
					"delim":    []any{",", " "},
					"group":    []any{},
					"map_to":   "channel",
					"name":     "Channel",
					"private":  false,
					"required": false,
					"type":     "list:string",
					"values":   []any{"wechat", "app", "extension", "webhook", "clawbot", "cmcc", "qq", "cp", "mail", "sms", "voice"},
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
					"default":   "html",
					"map_to":    "format",
					"name":      "Notify Format",
					"private":   false,
					"required":  false,
					"supported": []any{"html"},
					"type":      "choice:string",
					"values":    []any{"html", "markdown", "text"},
				},
				"mode": map[string]any{
					"alias_of": "channel",
				},
				"name": map[string]any{
					"map_to":   "webhook",
					"name":     "Webhook Name",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"option": map[string]any{
					"map_to":   "option",
					"name":     "Channel Option",
					"private":  false,
					"required": false,
					"type":     "string",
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
				"template": map[string]any{
					"map_to":   "template",
					"name":     "Template",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"json", "cloudMonitor", "jenkins", "route", "pay"},
				},
				"to": map[string]any{
					"alias_of": "targets",
					"delim":    []any{",", " "},
				},
				"token": map[string]any{
					"alias_of": "token",
				},
				"topic": map[string]any{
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
				"webhook": map[string]any{
					"alias_of": "name",
				},
			},
			"kwargs":    map[string]any{},
			"templates": []any{"{schema}://{token}", "{schema}://{token}/{targets}"},
			"tokens": map[string]any{
				"schema": map[string]any{
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []any{"pushplus", "wecom"},
				},
				"target_topic": map[string]any{
					"map_to":   "targets",
					"name":     "Target Topic",
					"prefix":   "#",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"target_user": map[string]any{
					"map_to":   "targets",
					"name":     "Target User",
					"prefix":   "@",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"targets": map[string]any{
					"delim":    []any{"/"},
					"group":    []any{"target_topic", "target_user"},
					"map_to":   "targets",
					"name":     "Targets",
					"private":  false,
					"required": false,
					"type":     "list:string",
				},
				"token": map[string]any{
					"map_to":   "token",
					"name":     "User Token",
					"private":  true,
					"regex":    []any{"^[a-z0-9_-]{32,64}$", "i"},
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
		"secure_protocols": []string{"pushplus", "wecom"},
		"service_name":     "Pushplus",
		"service_url":      "https://www.pushplus.plus/",
		"setup_url":        "https://appriseit.com/services/pushplus/",
	})
}
