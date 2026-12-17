package notify

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// ServerChan has three services, told apart by the token's prefix
// (upstream 2.4.0): Turbo (sctapi.ftqq.com), ServerChan3 (sctp<uid>t...) and
// ServerChan Max (scx-<uid>-...), the latter two on a per-user host.
const (
	serverChanURL    = "https://sctapi.ftqq.com/%s.send"
	serverChanSC3URL = "https://%s.push.ft07.com/send/%s.send"
	serverChanMaxURL = "https://%s.max.ft07.com/%s.send"
)

var (
	serverChanTokenRe = regexp.MustCompile(`(?i)^[a-z0-9-]+$`)
	serverChanMaxRe   = regexp.MustCompile(`^scx-([1-9][0-9]{0,19})-(.+)$`)
	serverChanSC3Re   = regexp.MustCompile(`^sctp([0-9]{1,63})t(.+)$`)
)

type ServerChanTarget struct {
	token     string
	notifyURL string
}

func NewServerChanTarget(target *ParsedURL) (*ServerChanTarget, error) {
	token := target.Host
	if raw := target.Query["token"]; raw != "" {
		token = raw
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, fmt.Errorf("missing token")
	}
	if !serverChanTokenRe.MatchString(token) {
		return nil, fmt.Errorf("invalid serverchan api token: %q", token)
	}

	notifyURL := fmt.Sprintf(serverChanURL, token)
	switch {
	case strings.HasPrefix(token, "scx-"):
		match := serverChanMaxRe.FindStringSubmatch(token)
		if match == nil {
			return nil, fmt.Errorf("invalid ServerChan Max api token")
		}
		notifyURL = fmt.Sprintf(serverChanMaxURL, match[1], token)
	case strings.HasPrefix(token, "sctp"):
		match := serverChanSC3Re.FindStringSubmatch(token)
		if match == nil {
			return nil, fmt.Errorf("invalid ServerChan3 api token")
		}
		notifyURL = fmt.Sprintf(serverChanSC3URL, match[1], token)
	}

	return &ServerChanTarget{token: token, notifyURL: notifyURL}, nil
}

func (s *ServerChanTarget) BuildRequest(body, title string, notifyType NotifyType) (RequestSpec, error) {
	values := url.Values{}
	values.Set("title", title)
	values.Set("desp", body)

	_ = notifyType

	headers := map[string]string{
		"Accept":       "*/*",
		"Content-Type": "application/x-www-form-urlencoded",
	}

	return RequestSpec{
		Method:  "POST",
		URL:     s.notifyURL,
		Headers: headers,
		Body:    values.Encode(),
	}, nil
}

// Send succeeds on a 200 whose JSON body reports code 0; ServerChan answers
// 200 for some failures, which only the code distinguishes (upstream 2.4.0).
func (s *ServerChanTarget) Send(body, title string, notifyType NotifyType) error {
	spec, err := s.BuildRequest(body, title, notifyType)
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
	if resp.StatusCode != http.StatusOK {
		return &HTTPStatusError{StatusCode: resp.StatusCode}
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var content map[string]any
	if json.Unmarshal(raw, &content) != nil {
		content = nil
	}
	if code, ok := content["code"].(float64); !ok || code != 0 {
		return fmt.Errorf("serverchan rejected the notification (code %v)", content["code"])
	}
	return nil
}

func init() {
	RegisterSchemaEntryOrdered(60, SchemaEntry{
		"service_name":       "ServerChan",
		"service_url":        "https://sct.ftqq.com/",
		"setup_url":          "https://appriseit.com/services/serverchan/",
		"attachment_support": false,
		"category":           "native",
		"enabled":            true,
		"protocols":          []string(nil),
		"secure_protocols":   []string{"schan"},
		"requirements": map[string]any{
			"details":              "",
			"packages_recommended": []string{},
			"packages_required":    []string{},
		},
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
					"supported": []any{"text"},
					"type":      "choice:string",
					"values":    []any{"html", "markdown", "text"},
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
			"templates": []any{"{schema}://{token}"},
			"tokens": map[string]any{
				"schema": map[string]any{
					"default":  "schan",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []any{"schan"},
				},
				"token": map[string]any{
					"map_to":   "token",
					"name":     "Token",
					"private":  true,
					"regex":    []any{"^[a-z0-9-]+$", "i"},
					"required": true,
					"type":     "string",
				},
			},
		},
	})
}
