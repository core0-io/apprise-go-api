package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// xMatters triggers an integration's workflow (upstream 2.2.0). The host is a
// company's xMatters instance (acme becomes acme.xmatters.com); auth is an
// API key as a query parameter, or a user and password.
var xmattersIntegrationRe = regexp.MustCompile(`(?i)^[a-z0-9][a-z0-9-]*$`)

type XMattersTarget struct {
	host, integrationID, apikey, user, password string
	port                                        int
	targets                                     []string
}

func NewXMattersTarget(target *ParsedURL) (*XMattersTarget, error) {
	if target.Host == "" {
		return nil, fmt.Errorf("an xMatters host is required")
	}
	entries := splitPath(target.Path)
	x := &XMattersTarget{host: target.Host, port: target.Port}
	if len(entries) > 0 {
		x.integrationID, entries = entries[0], entries[1:]
	}
	if !xmattersIntegrationRe.MatchString(x.integrationID) {
		return nil, fmt.Errorf("invalid xMatters integration id")
	}
	var lists []string
	lists = append(lists, entries...)
	for _, key := range []string{"to", "recipients"} {
		if raw := target.Query[key]; raw != "" {
			lists = append(lists, raw)
		}
	}
	x.targets = parseListNoWhitespace(lists...)
	if target.Password != "" && target.User != "" {
		x.user, x.password = target.User, target.Password
	} else if target.Password == "" {
		x.apikey = target.User
	}
	if raw := target.Query["apikey"]; raw != "" {
		x.apikey = raw
	}
	if x.user != "" && x.password != "" {
		x.apikey = ""
	}
	x.apikey = strings.TrimSpace(x.apikey)
	if x.apikey == "" && (x.user == "" || x.password == "") {
		return nil, fmt.Errorf("an xMatters API key, or a user and password, is required")
	}
	return x, nil
}

func (x *XMattersTarget) BuildRequest(body, title string, _ NotifyType) (RequestSpec, error) {
	summary := title
	if summary == "" {
		summary = string([]rune(body)[:min(250, len([]rune(body)))])
	}
	payload := map[string]any{"summary": summary, "message": body}
	if len(x.targets) > 0 {
		payload["recipients"] = strings.Join(x.targets, ",")
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return RequestSpec{}, err
	}
	host := x.host
	if !strings.Contains(host, ".") {
		host += ".xmatters.com"
	}
	if x.port > 0 {
		host = fmt.Sprintf("%s:%d", host, x.port)
	}
	u := fmt.Sprintf("https://%s/api/integration/1/functions/%s/triggers", host, url.PathEscape(x.integrationID))
	headers := map[string]string{"User-Agent": "Apprise", "Content-Type": "application/json"}
	if x.apikey != "" {
		u += "?" + url.Values{"apiKey": {x.apikey}}.Encode()
	} else {
		headers["Authorization"] = basicAuthHeader(x.user, x.password)
	}
	return RequestSpec{Method: http.MethodPost, URL: u, Headers: headers, Body: string(data)}, nil
}

func (x *XMattersTarget) Send(body, title string, notifyType NotifyType) error {
	spec, err := x.BuildRequest(body, title, notifyType)
	if err != nil {
		return err
	}
	return sendStatusIn(spec, http.StatusOK, http.StatusCreated, http.StatusAccepted)
}

func init() {
	RegisterSchemaEntryOrdered(198, SchemaEntry{
		"attachment_support": false,
		"category":           "native",
		"details": map[string]any{
			"args": map[string]any{
				"apikey": map[string]any{
					"alias_of": "apikey",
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
				"recipients": map[string]any{
					"alias_of": "targets",
					"delim":    []string{",", " "},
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
			"templates": []string{"{schema}://{apikey}@{host}/{integration_id}", "{schema}://{apikey}@{host}/{integration_id}/{targets}", "{schema}://{user}:{password}@{host}/{integration_id}", "{schema}://{user}:{password}@{host}/{integration_id}/{targets}"},
			"tokens": map[string]any{
				"apikey": map[string]any{
					"map_to":   "apikey",
					"name":     "API Key",
					"private":  true,
					"required": false,
					"type":     "string",
				},
				"host": map[string]any{
					"map_to":   "host",
					"name":     "Hostname",
					"private":  false,
					"required": true,
					"type":     "string",
				},
				"integration_id": map[string]any{
					"map_to":   "integration_id",
					"name":     "Integration ID",
					"private":  false,
					"regex":    []string{"^[a-z0-9][a-z0-9-]*$", "i"},
					"required": true,
					"type":     "string",
				},
				"password": map[string]any{
					"map_to":   "password",
					"name":     "Password",
					"private":  true,
					"required": false,
					"type":     "string",
				},
				"schema": map[string]any{
					"default":  "xmatters",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []string{"xmatters"},
				},
				"targets": map[string]any{
					"delim":    []string{"/"},
					"group":    []any{},
					"map_to":   "targets",
					"name":     "Targets",
					"private":  false,
					"required": false,
					"type":     "list:string",
				},
				"user": map[string]any{
					"map_to":   "user",
					"name":     "Username",
					"private":  false,
					"required": false,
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
		"secure_protocols": []string{"xmatters"},
		"service_name":     "xMatters",
		"service_url":      "https://www.xmatters.com/",
		"setup_url":        "https://appriseit.com/services/xmatters/",
	})
}
