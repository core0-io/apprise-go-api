package main

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode"
)

// urlList is the request's "urls": an array of URLs, or one string of them as
// the Apprise API takes it ("slack://…, mailtos://…").
type urlList []string

func (l *urlList) UnmarshalJSON(raw []byte) error {
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		*l = list
		return nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return errors.New("urls: want an array of URLs or a string of them")
	}
	*l = splitURLs(s)
	return nil
}

// urlStartRE finds where a URL begins: a scheme and :// at the start of the
// string or after commas, semicolons or whitespace.
var urlStartRE = regexp.MustCompile(`(?i)(?:^|[\s,;]+)[a-z0-9]{1,32}://`)

// isURLDelim is Apprise's STRING_DELIMITERS: brackets, semicolons, commas
// and whitespace.
func isURLDelim(r rune) bool {
	return strings.ContainsRune("[];,", r) || unicode.IsSpace(r)
}

// isURLSep is what separates one URL from the next: commas, semicolons and
// whitespace (not brackets, which close an IPv6 host).
func isURLSep(r rune) bool {
	return r == ',' || r == ';' || unicode.IsSpace(r)
}

// splitURLs splits a string of URLs as Apprise's parse_urls does: only at
// delimiters followed by another scheme://, so a comma inside a URL
// (mailtos://…?to=a@x.com,b@x.com) stays in it. A string with no URL in it is
// split on any delimiter, so each piece is reported as invalid.
func splitURLs(s string) []string {
	locs := urlStartRE.FindAllStringIndex(s, -1)
	if len(locs) == 0 {
		return strings.FieldsFunc(s, isURLDelim)
	}
	out := strings.FieldsFunc(s[:locs[0][0]], isURLDelim)
	for i, loc := range locs {
		end := len(s)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		if u := strings.TrimFunc(s[loc[0]:end], isURLSep); u != "" {
			out = append(out, u)
		}
	}
	return out
}
