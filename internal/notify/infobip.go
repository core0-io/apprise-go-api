package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Infobip sends SMS through a customer's API host (upstream 2.2.0); a short
// host (xyz) is xyz.api.infobip.com. The reply's message status decides
// success: an UNDELIVERABLE, EXPIRED or REJECTED group is a failure.
type InfobipTarget struct {
	deliveryTracker
	apikey, host, source string
	targets              []string
}

func NewInfobipTarget(target *ParsedURL) (*InfobipTarget, error) {
	i := &InfobipTarget{apikey: strings.TrimSpace(target.User), host: target.Host}
	if raw := target.Query["key"]; raw != "" {
		i.apikey = raw
	}
	if i.apikey == "" {
		return nil, fmt.Errorf("an Infobip API key is required")
	}
	if i.host == "" {
		return nil, fmt.Errorf("an Infobip API host is required")
	}
	if !strings.Contains(i.host, ".") {
		i.host += ".api.infobip.com"
	}
	entries := splitPath(target.Path)
	entries = append(entries, parseDelimitedList(target.Query["to"])...)
	i.targets, _ = phoneTargets(entries)
	if raw, ok := target.Query["from"]; ok && raw != "" {
		i.source = strings.TrimSpace(raw)
	}
	return i, nil
}

func (i *InfobipTarget) requestFor(body, phone string) (RequestSpec, error) {
	message := map[string]any{"destinations": []any{map[string]any{"to": phone}}, "content": map[string]any{"text": body}}
	if i.source != "" {
		message["sender"] = i.source
	}
	data, err := json.Marshal(map[string]any{"messages": []any{message}})
	if err != nil {
		return RequestSpec{}, err
	}
	return RequestSpec{Method: http.MethodPost, URL: "https://" + i.host + "/sms/3/messages", Headers: map[string]string{
		"User-Agent": "Apprise", "Authorization": "App " + i.apikey, "Content-Type": "application/json", "Accept": "application/json",
	}, Body: string(data)}, nil
}

func (i *InfobipTarget) BuildRequest(body, _ string, _ NotifyType) (RequestSpec, error) {
	if len(i.targets) == 0 {
		return RequestSpec{}, fmt.Errorf("no Infobip recipients")
	}
	return i.requestFor(body, i.targets[0])
}

func (i *InfobipTarget) Send(body, _ string, _ NotifyType) error {
	if len(i.targets) == 0 {
		return fmt.Errorf("no Infobip recipients")
	}
	var outcome sendOutcome
	for _, phone := range i.targets {
		if i.isDelivered(phone) {
			continue
		}
		spec, err := i.requestFor(body, phone)
		if err == nil {
			err = sendJSONExpect(spec, []int{http.StatusOK}, func(reply map[string]any) error {
				messages, _ := reply["messages"].([]any)
				for _, m := range messages {
					entry, _ := m.(map[string]any)
					status, _ := entry["status"].(map[string]any)
					switch status["groupName"] {
					case "UNDELIVERABLE", "EXPIRED", "REJECTED":
						return fmt.Errorf("infobip: %v", status["groupName"])
					}
				}
				return nil
			})
		}
		outcome.record(err)
		if err == nil {
			i.markDelivered(phone)
		}
	}
	return outcome.err()
}

func init() {
	RegisterSchemaEntryOrdered(201, SchemaEntry{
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
			"templates": []string{"{schema}://{apikey}@{host}/{targets}"},
			"tokens": map[string]any{
				"apikey": map[string]any{
					"map_to":   "apikey",
					"name":     "API Key",
					"private":  true,
					"required": true,
					"type":     "string",
				},
				"host": map[string]any{
					"map_to":   "host",
					"name":     "Hostname",
					"private":  false,
					"required": true,
					"type":     "string",
				},
				"schema": map[string]any{
					"default":  "infobip",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []string{"infobip"},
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
		"secure_protocols": []string{"infobip"},
		"service_name":     "Infobip",
		"service_url":      "https://www.infobip.com/",
		"setup_url":        "https://appriseit.com/services/infobip/",
	})
}
