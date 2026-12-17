package notify

import (
	"regexp"
	"sort"
	"strings"
)

// Helpers shared by the services ported from Apprise 2.2-2.4.

// phoneTargets keeps the entries that are phone numbers (upstream's
// is_phone_no: digits only, 10 to 14 long), in the order given, and the rest
// as invalid, as the SMS plugins collect them.
func phoneTargets(entries []string) (valid, invalid []string) {
	for _, entry := range entries {
		if number, ok := normalizePhone(entry); ok {
			valid = append(valid, number)
		} else if strings.TrimSpace(entry) != "" {
			invalid = append(invalid, entry)
		}
	}
	return valid, invalid
}

var listDelimitersNoWhitespace = regexp.MustCompile(`[,;]+`)

// parseListNoWhitespace is upstream's parse_list(allow_whitespace=False):
// split on commas and semicolons only, trimmed, sorted and unique.
func parseListNoWhitespace(values ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, value := range values {
		for _, part := range listDelimitersNoWhitespace.Split(value, -1) {
			if part = strings.TrimSpace(part); part != "" && !seen[part] {
				seen[part] = true
				out = append(out, part)
			}
		}
	}
	sort.Strings(out)
	return out
}

// parseListSorted is upstream's parse_list: split on commas, semicolons and
// whitespace, sorted and unique.
func parseListSorted(values ...string) []string {
	var parts []string
	for _, value := range values {
		parts = append(parts, parseDelimitedList(value)...)
	}
	return sortedUniqueTargets(parts)
}
