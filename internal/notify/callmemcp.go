package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
)

// CallMeMCP (/call-me) texts a US/Canada number through callmemcp.com
// (upstream 2.4.0). The reply says whether it was delivered.
var (
	callMeNumber     = regexp.MustCompile(`^[1-9][0-9]{9}$`)
	callMeSeparators = regexp.MustCompile(`[\s().-]+`)
)

type CallMeMCPTarget struct {
	number string
}

func NewCallMeMCPTarget(target *ParsedURL) (*CallMeMCPTarget, error) {
	number := target.Host
	if raw := target.Query["to"]; raw != "" {
		number = raw
	}
	digits := callMeSeparators.ReplaceAllString(number, "")
	if !callMeNumber.MatchString(digits) {
		return nil, fmt.Errorf("a CallMeMCP number must be exactly 10 digits")
	}
	return &CallMeMCPTarget{number: digits}, nil
}

func (c *CallMeMCPTarget) BuildRequest(body, _ string, _ NotifyType) (RequestSpec, error) {
	data, err := json.Marshal(map[string]any{"to": c.number, "body": body, "from": "Apprise"})
	if err != nil {
		return RequestSpec{}, err
	}
	return RequestSpec{
		Method: http.MethodPost,
		URL:    "https://callmemcp.com/text",
		Headers: map[string]string{
			"User-Agent":   "Apprise",
			"Content-Type": "application/json",
			"Accept":       "application/json",
		},
		Body: string(data),
	}, nil
}

func (c *CallMeMCPTarget) Send(body, title string, notifyType NotifyType) error {
	spec, err := c.BuildRequest(body, title, notifyType)
	if err != nil {
		return err
	}
	return sendJSONExpect(spec, []int{http.StatusOK}, func(reply map[string]any) error {
		if delivered, _ := reply["delivered"].(bool); !delivered {
			return fmt.Errorf("callmemcp did not deliver the message: %v", reply["notice"])
		}
		return nil
	})
}

func init() {
	RegisterSchemaEntryOrdered(197, SchemaEntry{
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
					"alias_of": "number",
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
			"templates": []string{"{schema}://{number}"},
			"tokens": map[string]any{
				"number": map[string]any{
					"map_to":   "number",
					"name":     "Number",
					"private":  true,
					"required": true,
					"type":     "string",
				},
				"schema": map[string]any{
					"default":  "callmemcp",
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []string{"callmemcp"},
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
		"secure_protocols": []string{"callmemcp"},
		"service_name":     "CallMeMCP",
		"service_url":      "https://callmemcp.com/",
		"setup_url":        "https://appriseit.com/services/callmemcp/",
	})
}
