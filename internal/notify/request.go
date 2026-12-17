package notify

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

type RequestSpec struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

func (r RequestSpec) HTTPRequest() (*http.Request, error) {
	var bodyReader *strings.Reader
	if r.Body != "" {
		bodyReader = strings.NewReader(r.Body)
	} else {
		bodyReader = strings.NewReader("")
	}

	req, err := http.NewRequest(r.Method, r.URL, bodyReader)
	if err != nil {
		return nil, err
	}

	for key, value := range r.Headers {
		req.Header.Set(key, value)
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "*/*")
	}

	return req, nil
}

func SendRequest(spec RequestSpec) error {
	req, err := spec.HTTPRequest()
	if err != nil {
		return err
	}

	resp, err := httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return &HTTPStatusError{StatusCode: resp.StatusCode}
	}

	return nil
}

type HTTPStatusError struct {
	StatusCode int
}

func (e *HTTPStatusError) Error() string {
	return "unexpected status: " + http.StatusText(e.StatusCode)
}

// sendStatusIn sends spec and succeeds only on one of the listed status
// codes, for providers whose upstream checks an exact set (for the
// 2.4.0 port).
func sendStatusIn(spec RequestSpec, ok ...int) error {
	req, err := spec.HTTPRequest()
	if err != nil {
		return err
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	for _, code := range ok {
		if resp.StatusCode == code {
			return nil
		}
	}
	return &HTTPStatusError{StatusCode: resp.StatusCode}
}

// sendJSONExpect sends spec, requires one of okStatuses, then hands the JSON
// reply (nil when it is not a JSON object) to check, for providers whose
// upstream reads the reply to decide success (for the 2.4.0 port).
func sendJSONExpect(spec RequestSpec, okStatuses []int, check func(map[string]any) error) error {
	req, err := spec.HTTPRequest()
	if err != nil {
		return err
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	ok := false
	for _, code := range okStatuses {
		ok = ok || resp.StatusCode == code
	}
	if !ok {
		return &HTTPStatusError{StatusCode: resp.StatusCode}
	}
	if check == nil {
		return nil
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var content map[string]any
	if json.Unmarshal(raw, &content) != nil {
		content = nil
	}
	return check(content)
}
