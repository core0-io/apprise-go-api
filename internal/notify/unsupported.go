package notify

import "strings"

// UnsupportedSchemas are upstream schemas this port deliberately does not
// implement. Listing one is a decision rather than a shortcut: it says the
// gap is known and accepted, so anything *not* listed staying unimplemented
// remains a test failure.
//
// blink1 drives a USB HID device attached to the machine running Apprise.
// Supporting it means cgo and a HID library, which costs the pure-Go static
// build, and it is the least likely of anything here to be reached through a
// Go port running in a container.
var UnsupportedSchemas = map[string]struct{}{
	"blink1": {},

	// Services Apprise added in 2.2.0-2.4.0 that the 2.4.0 port has
	// not brought over yet, to be ported as they are needed (see PORTS.md).
	// Removing one here without porting it turns the schema tests red.
	"acs":         {},
	"awswhatsapp": {},
	"bale":        {},
	"callmebot":   {},
	"cm":          {},
	"cups":        {},
	"cupss":       {},
	"firehydrant": {},
	"groundmail":  {},
	"gupshup":     {},
	"instagram":   {},
	"ipp":         {},
	"ipps":        {},
	"kakao":       {},
	"kakaotalk":   {},
	"kaleyra":     {},
	"klr":         {},
	"max":         {},
	"nostr":       {},
	"opsimate":    {},
	"opsimates":   {},
	"opush":       {},
	"smstunnel":   {},
	"sparetext":   {},
	"sparetexts":  {},
	"taskade":     {},
	"teltonika":   {},
	"teltonikas":  {},
	"textbee":     {},
	"vikunja":     {},
	"vikunjas":    {},
	"vk":          {},
	"waha":        {},
	"wahas":       {},
	"whapi":       {},
	"wirepusher":  {},
}

// IsKnownGapSchema reports whether a schema is a known, accepted gap. The
// name avoids IsUnsupportedSchema, which already answers a different
// question: whether an error was an unsupported-schema error.
func IsKnownGapSchema(schema string) bool {
	_, ok := UnsupportedSchemas[strings.ToLower(strings.TrimSpace(schema))]

	return ok
}
