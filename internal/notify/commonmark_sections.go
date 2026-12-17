package notify

import (
	"strings"
	"unicode"
)

// commonmarkSections splits Markdown into intro text and (heading, text)
// sections, as upstream's conversion.commonmark.commonmark_sections: for
// services that show a message as titled fields (Discord, Fluxer).
// Headings are cut to nameMax; section text longer than valueMax continues
// in further sections under the same heading; a heading with no text gets "".
// Indexing is by code point, as upstream's str. (ported for 2.4.0)
func commonmarkSections(markdown string, nameMax, valueMax int) (string, []markdownSection) {
	text := []rune(markdown)
	description := ""
	n := len(text)
	idx := 0
	for idx < n && unicode.IsSpace(text[idx]) {
		idx++
	}
	if idx < n && text[idx] != '#' {
		tail := len([]rune(strings.TrimRightFunc(markdown, unicode.IsSpace)))
		end := sectionTextEnd(text, idx+1, tail)
		description = strings.TrimSpace(string(text[idx:end]))
	}
	if description != "" {
		markdown = strings.Replace(markdown, description, "", 1)
		text = []rune(markdown)
	}
	n = len(text)
	tail := len([]rune(strings.TrimRightFunc(markdown, unicode.IsSpace)))

	var sections []markdownSection
	pos := 0
	for {
		hashIdx := runeIndex(text, '#', pos, n)
		if hashIdx == -1 {
			break
		}
		lineEnd := runeIndex(text, '\n', hashIdx, n)
		if lineEnd == -1 {
			lineEnd = n
		}
		idx := hashIdx + 1
		for idx < lineEnd && strings.ContainsRune("# \t\v", text[idx]) {
			idx++
		}
		if idx == lineEnd {
			if idx == hashIdx+1 {
				pos = hashIdx + 1
				continue
			}
			idx--
		}
		name := []rune(strings.Trim(string(text[idx:lineEnd]), "#`* \r\n\t\v"))
		if len(name) > nameMax {
			name = name[:nameMax]
		}
		idx = min(lineEnd+1, n)
		for idx < n && unicode.IsSpace(text[idx]) {
			idx++
		}
		body := ""
		pos = idx
		if idx+1 < n && text[idx] != '#' {
			pos = sectionTextEnd(text, idx+2, tail)
			body = strings.TrimSpace(string(text[idx:pos]))
		}
		if body == "" {
			sections = append(sections, markdownSection{Name: string(name)})
			continue
		}
		for _, part := range smartSplit(body, valueMax, "text") {
			sections = append(sections, markdownSection{Name: string(name), Value: part})
		}
	}
	return description, sections
}

type markdownSection struct {
	Name  string
	Value string
}

// sectionTextEnd is where intro or section text starting near start ends:
// at trailing whitespace, or before the next heading line.
func sectionTextEnd(text []rune, start, tail int) int {
	hashIdx := runeIndex(text, '#', start, tail)
	for hashIdx != -1 {
		wsIdx := hashIdx
		for wsIdx > start && unicode.IsSpace(text[wsIdx-1]) {
			wsIdx--
		}
		for i := wsIdx; i < hashIdx; i++ {
			if text[i] == '\r' || text[i] == '\n' {
				return i
			}
		}
		hashIdx = runeIndex(text, '#', hashIdx+1, tail)
	}
	return max(start, tail)
}

// runeIndex is str.find(ch, from, to) over code points.
func runeIndex(text []rune, ch rune, from, to int) int {
	if to > len(text) {
		to = len(text)
	}
	for i := max(from, 0); i < to; i++ {
		if text[i] == ch {
			return i
		}
	}
	return -1
}
