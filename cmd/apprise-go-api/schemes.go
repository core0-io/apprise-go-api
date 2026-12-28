package main

//go:generate go run ./internal/gen

import (
	"fmt"
	"sort"
	"strings"
)

// schemeClass is how a scheme's plugin reaches the network, as internal/gen
// determined it from apprise-go's source. It decides what may be enabled.
type schemeClass int

const (
	// classHTTP plugins send through net/http, so the egress filter applies to
	// them. They are what an empty APPRISE_SCHEMES enables.
	classHTTP schemeClass = iota
	// classSocket plugins open their own connections (SMTP, AMQP, MQTT, IRC,
	// XMPP, syslog, …), which the egress filter cannot see. Each must be named
	// in APPRISE_SCHEMES, and only for URLs from trusted callers.
	classSocket
	// classLocal plugins talk to the host's desktop or run commands. Never
	// enabled.
	classLocal
	// classUnknown plugins could not be classified. Never enabled; pin them in
	// policy.json once reviewed.
	classUnknown
)

func (c schemeClass) String() string {
	return [...]string{"http", "socket", "local", "unknown"}[c]
}

// allHTTP in APPRISE_SCHEMES stands for every http-class scheme, so that
// "@http,mailtos" adds SMTP to the default set.
const allHTTP = "@http"

// enabledSchemes resolves APPRISE_SCHEMES (comma-separated) against the
// generated classes. Empty means every http-class scheme. Naming a local or
// unknown scheme, or one apprise-go does not support, is an error: a
// misconfiguration should stop the server, not be silently narrowed.
func enabledSchemes(spec string) (map[string]schemeClass, error) {
	out := map[string]schemeClass{}
	addHTTP := func() {
		for s, c := range schemeClasses {
			if c == classHTTP {
				out[s] = c
			}
		}
	}
	spec = strings.TrimSpace(spec)
	if spec == "" {
		addHTTP()
		return out, nil
	}
	for _, raw := range strings.Split(spec, ",") {
		s := strings.ToLower(strings.TrimSpace(raw))
		if s == "" {
			continue
		}
		if s == allHTTP {
			addHTTP()
			continue
		}
		c, ok := schemeClasses[s]
		if !ok {
			return nil, fmt.Errorf("APPRISE_SCHEMES: %q is not a scheme apprise-go %s supports", s, appriseGoVersion)
		}
		if c == classLocal || c == classUnknown {
			return nil, fmt.Errorf("APPRISE_SCHEMES: %q is a %s plugin and cannot be enabled", s, c)
		}
		out[s] = c
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("APPRISE_SCHEMES: no schemes enabled")
	}
	return out, nil
}

func sortedSchemes(m map[string]schemeClass) []string {
	out := make([]string, 0, len(m))
	for s := range m {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// schemeOf is a notification URL's scheme, lower-cased, or "" when the URL
// has none.
func schemeOf(rawURL string) string {
	i := strings.Index(rawURL, "://")
	if i <= 0 {
		return ""
	}
	return strings.ToLower(rawURL[:i])
}
