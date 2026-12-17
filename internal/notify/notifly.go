package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Notifly triggers a workflow for each subscriber (upstream 2.4.0), each with
// an idempotency key kept across retries.
type NotiflyTarget struct {
	deliveryTracker
	apikey, workflow string
	targets          []string
	extras           map[string]string
}

func NewNotiflyTarget(target *ParsedURL) (*NotiflyTarget, error) {
	n := &NotiflyTarget{apikey: strings.TrimSpace(target.Host), extras: map[string]string{}}
	if n.apikey == "" {
		return nil, fmt.Errorf("a Notifly API key is required")
	}
	entries := splitPath(target.Path)
	if len(entries) > 0 {
		n.workflow, entries = entries[0], entries[1:]
	}
	if strings.TrimSpace(n.workflow) == "" {
		return nil, fmt.Errorf("a Notifly workflow is required")
	}
	if raw := target.Query["to"]; raw != "" {
		entries = append(entries, raw)
	}
	n.targets = parseListSorted(entries...)
	for key, value := range target.QueryPayload {
		n.extras[key] = value
	}
	return n, nil
}

func (n *NotiflyTarget) requestFor(body, title string, notifyType NotifyType, target string) (RequestSpec, error) {
	inner := map[string]any{"title": title, "body": body, "type": string(notifyType)}
	for key, value := range n.extras {
		inner[key] = value
	}
	data, err := json.Marshal(map[string]any{"name": n.workflow, "to": map[string]any{"subscriberId": target}, "payload": inner})
	if err != nil {
		return RequestSpec{}, err
	}
	key := n.recall("idempotency:" + target)
	if key == "" {
		key = newUUIDv4()
		n.remember("idempotency:"+target, key)
	}
	return RequestSpec{Method: http.MethodPost, URL: "https://api.notifly.io/v1/events/trigger", Headers: map[string]string{
		"User-Agent": "Apprise", "Content-Type": "application/json", "Accept": "application/json",
		"Authorization": "ApiKey " + n.apikey, "Idempotency-Key": key,
	}, Body: string(data)}, nil
}

func (n *NotiflyTarget) BuildRequest(body, title string, notifyType NotifyType) (RequestSpec, error) {
	if len(n.targets) == 0 {
		return RequestSpec{}, fmt.Errorf("no Notifly subscribers")
	}
	return n.requestFor(body, title, notifyType, n.targets[0])
}

func (n *NotiflyTarget) Send(body, title string, notifyType NotifyType) error {
	if len(n.targets) == 0 {
		return fmt.Errorf("no Notifly subscribers")
	}
	var outcome sendOutcome
	for _, target := range n.targets {
		if n.isDelivered(target) {
			continue
		}
		spec, err := n.requestFor(body, title, notifyType, target)
		if err == nil {
			err = sendJSONExpect(spec, []int{http.StatusOK, http.StatusCreated}, func(reply map[string]any) error {
				data, ok := reply["data"].(map[string]any)
				if !ok {
					return nil
				}
				if acknowledged, _ := data["acknowledged"].(bool); acknowledged && data["status"] == "processed" {
					return nil
				}
				return fmt.Errorf("notifly status=%v", data["status"])
			})
		}
		outcome.record(err)
		if err == nil {
			n.markDelivered(target)
		}
	}
	return outcome.err()
}

func init() {
	RegisterSchemaEntryOrdered(199, SchemaEntry{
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
			"kwargs": map[string]any{
				"payload_extras": map[string]any{
					"map_to":   "payload_extras",
					"name":     "Payload Extras",
					"prefix":   ":",
					"private":  false,
					"required": false,
					"type":     "string",
				},
			},
			"templates": []string{"{schema}://{apikey}/{workflow}/{targets}"},
			"tokens": map[string]any{
				"apikey": map[string]any{
					"map_to":   "apikey",
					"name":     "API Key",
					"private":  true,
					"required": true,
					"type":     "string",
				},
				"schema": map[string]any{
					"default":  "notifly",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []string{"notifly"},
				},
				"target_subscriber": map[string]any{
					"map_to":   "targets",
					"name":     "Subscriber ID",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"targets": map[string]any{
					"delim":    []string{"/"},
					"group":    []string{"target_subscriber"},
					"map_to":   "targets",
					"name":     "Subscribers",
					"private":  false,
					"required": true,
					"type":     "list:string",
				},
				"workflow": map[string]any{
					"map_to":   "workflow",
					"name":     "Workflow",
					"private":  false,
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
		"secure_protocols": []string{"notifly"},
		"service_name":     "Notifly",
		"service_url":      "https://notifly.io",
		"setup_url":        "https://appriseit.com/services/notifly/",
	})
}
