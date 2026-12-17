package notify

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Telesign sends SMS with a customer id and API key (upstream 2.2.0).
type TelesignTarget struct {
	deliveryTracker
	customerID, apikey, messageType, source string
	targets                                 []string
}

func NewTelesignTarget(target *ParsedURL) (*TelesignTarget, error) {
	t := &TelesignTarget{customerID: strings.TrimSpace(target.User), apikey: strings.TrimSpace(target.Password), messageType: "ARN"}
	if raw := target.Query["key"]; raw != "" {
		t.apikey = raw
	}
	if t.customerID == "" {
		return nil, fmt.Errorf("a Telesign customer id is required")
	}
	if t.apikey == "" {
		return nil, fmt.Errorf("a Telesign API key is required")
	}
	if raw := strings.TrimSpace(target.Query["type"]); raw != "" {
		t.messageType = strings.ToUpper(raw)
		if t.messageType != "ARN" && t.messageType != "OTP" && t.messageType != "MKT" {
			return nil, fmt.Errorf("invalid Telesign message type %q", raw)
		}
	}
	if raw := target.Query["from"]; raw != "" {
		t.source = strings.TrimSpace(raw)
	}
	var entries []string
	if target.Host != "" {
		entries = append(entries, target.Host)
	}
	entries = append(entries, splitPath(target.Path)...)
	entries = append(entries, parseDelimitedList(target.Query["to"])...)
	t.targets, _ = phoneTargets(entries)
	return t, nil
}

func (t *TelesignTarget) requestFor(body, phone string) RequestSpec {
	form := url.Values{"phone_number": {phone}, "message": {body}, "message_type": {t.messageType}}
	if t.source != "" {
		form.Set("sender_id", t.source)
	}
	return RequestSpec{Method: http.MethodPost, URL: "https://rest-ww.telesign.com/v1/messaging", Headers: map[string]string{
		"User-Agent": "Apprise", "Accept": "application/json", "Content-Type": "application/x-www-form-urlencoded",
		"Authorization": basicAuthHeader(t.customerID, t.apikey),
	}, Body: form.Encode()}
}

func (t *TelesignTarget) BuildRequest(body, _ string, _ NotifyType) (RequestSpec, error) {
	if len(t.targets) == 0 {
		return RequestSpec{}, fmt.Errorf("no Telesign recipients")
	}
	return t.requestFor(body, t.targets[0]), nil
}

func (t *TelesignTarget) Send(body, _ string, _ NotifyType) error {
	if len(t.targets) == 0 {
		return fmt.Errorf("no Telesign recipients")
	}
	var outcome sendOutcome
	for _, phone := range t.targets {
		if t.isDelivered(phone) {
			continue
		}
		err := sendStatusIn(t.requestFor(body, phone), http.StatusOK)
		outcome.record(err)
		if err == nil {
			t.markDelivered(phone)
		}
	}
	return outcome.err()
}

func init() {
	RegisterSchemaEntryOrdered(203, SchemaEntry{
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
				"from": map[string]any{
					"map_to":   "source",
					"name":     "Sender ID",
					"private":  false,
					"required": false,
					"type":     "string",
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
				"type": map[string]any{
					"default":  "ARN",
					"map_to":   "message_type",
					"name":     "Message Type",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []string{"ARN", "OTP", "MKT"},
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
			"templates": []string{"{schema}://{customer_id}:{apikey}@{targets}"},
			"tokens": map[string]any{
				"apikey": map[string]any{
					"map_to":   "password",
					"name":     "API Key",
					"private":  true,
					"required": true,
					"type":     "string",
				},
				"customer_id": map[string]any{
					"map_to":   "user",
					"name":     "Customer ID",
					"private":  false,
					"required": true,
					"type":     "string",
				},
				"schema": map[string]any{
					"default":  "telesign",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []string{"telesign"},
				},
				"target_phone": map[string]any{
					"map_to":   "targets",
					"name":     "Target Phone No",
					"prefix":   "+",
					"private":  false,
					"regex":    []string{"^[0-9\\s)(+-]+$", "i"},
					"required": false,
					"type":     "string",
				},
				"targets": map[string]any{
					"delim":    []string{"/"},
					"group":    []string{"target_phone"},
					"map_to":   "targets",
					"name":     "Targets",
					"private":  false,
					"required": true,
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
		"secure_protocols": []string{"telesign"},
		"service_name":     "Telesign",
		"service_url":      "https://www.telesign.com/",
		"setup_url":        "https://appriseit.com/services/telesign/",
	})
}
