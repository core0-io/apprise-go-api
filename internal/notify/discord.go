package notify

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const discordWebhookBase = "https://discord.com/api/webhooks"

// Discord accepts at most this many files in one message.
const discordMaxAttachments = 10

type DiscordTarget struct {
	deliveryTracker
	webhookID      string
	webhookToken   string
	username       string
	tts            bool
	avatar         bool
	avatarURL      string
	threadID       string
	flags          int
	format         string
	batch          bool
	templatePath   string
	templateTokens map[string]string

	// embed options: Markdown headings become fields (10 per message),
	// an optional footer and logo, a thumbnail, and a link on the title
	fields       bool
	footer       bool
	footerLogo   bool
	includeImage bool
	href         string
	// ping names users (<@id>), roles (<@&id>) or @everyone/@here to mention
	ping []string
}

func NewDiscordTarget(target *ParsedURL) (*DiscordTarget, error) {
	webhookID := target.Host
	segments := splitPath(target.Path)
	if webhookID == "" || len(segments) == 0 {
		return nil, fmt.Errorf("missing webhook credentials")
	}
	webhookToken := segments[0]

	tts := parseBoolWithDefault(target.Query["tts"], false)
	avatar := true
	if rawAvatar, ok := target.Query["avatar"]; ok {
		avatar = parseBoolWithDefault(rawAvatar, true)
	}
	avatarURL := ""
	if rawAvatarURL, ok := target.Query["avatar_url"]; ok && rawAvatarURL != "" {
		avatarURL = rawAvatarURL
	}

	threadID := strings.TrimSpace(target.Query["thread"])
	href, hrefSet := target.Query["href"]
	urlLink, urlSet := target.Query["url"]
	if !hrefSet && urlSet {
		href = urlLink
	}
	format := normalizeDiscordFormat(targetNotifyFormat(target))
	if format == "" {
		// a thread, or a link given as ?url=, implies Markdown (embeds)
		if threadID != "" || (!hrefSet && urlSet) {
			format = "markdown"
		} else {
			format = "text"
		}
	}

	flags := 0
	if rawFlags := strings.TrimSpace(target.Query["flags"]); rawFlags != "" {
		value, err := strconv.Atoi(rawFlags)
		if err != nil || value < 0 {
			return nil, fmt.Errorf("invalid flags")
		}
		flags = value
	}

	// :key=value pairs are substituted into the template.
	templateTokens := map[string]string{}
	for key, value := range target.QueryPayload {
		templateTokens[key] = value
	}

	return &DiscordTarget{
		webhookID:    webhookID,
		webhookToken: webhookToken,
		username:     target.User,
		tts:          tts,
		avatar:       avatar,
		avatarURL:    avatarURL,
		threadID:     threadID,
		flags:        flags,
		format:       format,
		// Batching only affects how attachments are grouped, which this port
		// does not send; it is accepted so the URL round-trips.
		batch:          parseBoolWithDefault(target.Query["batch"], true),
		templatePath:   strings.TrimSpace(target.Query["template"]),
		templateTokens: templateTokens,
		fields:         parseBoolWithDefault(target.Query["fields"], true),
		footer:         parseBoolWithDefault(target.Query["footer"], false),
		footerLogo:     parseBoolWithDefault(target.Query["footer_logo"], true),
		includeImage:   parseBoolWithDefault(target.Query["image"], false),
		href:           href,
		ping:           parseDelimitedList(target.Query["ping"]),
	}, nil
}

func (d *DiscordTarget) buildPayload(body, title string, notifyType NotifyType) (map[string]any, error) {
	payloads, err := d.buildPayloads(body, title, notifyType)
	if err != nil {
		return nil, err
	}
	return payloads[0], nil
}

// buildPayloads is the message and, when its Markdown has more than ten
// headings, a further message for each next ten fields (upstream's send).
func (d *DiscordTarget) buildPayloads(body, title string, notifyType NotifyType) ([]map[string]any, error) {
	payload := map[string]any{
		"tts":  d.tts,
		"wait": !d.tts,
	}

	if d.flags > 0 {
		payload["flags"] = d.flags
	}

	if d.avatar {
		if d.avatarURL != "" {
			payload["avatar_url"] = d.avatarURL
		} else {
			payload["avatar_url"] = defaultImageURL(notifyType)
		}
	}

	if d.username != "" {
		payload["username"] = d.username
	}

	// A template defines the whole message, so the embed and content the
	// plugin would otherwise build are skipped entirely.
	if d.templatePath != "" {
		rendered, err := renderNotifyTemplate(d.templatePath, d.templateTokens, body, title, notifyType, "256x256")
		if err != nil {
			return nil, err
		}
		if err := validateWebhookTemplate(rendered); err != nil {
			return nil, err
		}
		for key, value := range rendered {
			payload[key] = value
		}
		return []map[string]any{payload}, nil
	}

	// Mentions: in embed mode those written in the body count too.
	var mentions map[string]any
	if d.format == "markdown" {
		mentions = discordMentions(append([]string{body}, d.ping...)...)
	} else if len(d.ping) > 0 {
		mentions = discordMentions(d.ping...)
	}
	for key, value := range mentions {
		payload[key] = value
	}

	if body == "" {
		return []map[string]any{payload}, nil
	}
	var extra [][]any
	if d.format == "markdown" {
		embed := map[string]any{
			"author": map[string]any{
				"name": "Apprise",
				"url":  appriseAppURL,
			},
			"title":       title,
			"description": body,
			"color":       appriseColorInt(notifyType),
		}
		if d.href != "" {
			embed["url"] = d.href
		}
		if d.footer {
			footer := map[string]any{"text": appriseAppDesc}
			if d.footerLogo {
				footer["icon_url"] = appriseLogoURL(notifyType)
			}
			embed["footer"] = footer
		}
		if d.includeImage {
			embed["thumbnail"] = map[string]any{"url": defaultImageURL(notifyType), "height": 256, "width": 256}
		}
		if d.fields {
			description, fields := discordFields(body)
			embed["description"] = description
			if len(fields) > 0 {
				embed["fields"] = fields[:min(10, len(fields))]
				for start := 10; start < len(fields); start += 10 {
					extra = append(extra, fields[start:min(start+10, len(fields))])
				}
			}
		}
		payload["embeds"] = []any{embed}
	} else {
		content := body
		if title != "" {
			content = title + "\r\n" + body
		}
		if ping, ok := payload["content"].(string); ok {
			content += ping
		}
		payload["content"] = content
	}

	payloads := []map[string]any{payload}
	for _, fields := range extra {
		next := map[string]any{}
		for key, value := range payload {
			next[key] = value
		}
		embed := map[string]any{}
		for key, value := range payload["embeds"].([]any)[0].(map[string]any) {
			embed[key] = value
		}
		embed["description"] = ""
		embed["fields"] = fields
		next["embeds"] = []any{embed}
		payloads = append(payloads, next)
	}
	return payloads, nil
}

// discordFields turns Markdown headings into embed fields, each section
// shown as a code block -- unless it holds a code block of its own, which
// Discord would end early, so it is sent as written (upstream 2.4.0).
func discordFields(markdown string) (string, []any) {
	description, sections := commonmarkSections(markdown, 256, 1024-10)
	fields := make([]any, 0, len(sections))
	for _, section := range sections {
		if section.Value == "" {
			fields = append(fields, map[string]any{"name": section.Name, "value": "```\n```"})
			continue
		}
		value := strings.TrimRightFunc(section.Value, unicode.IsSpace)
		if !strings.Contains(value, "```") {
			value = "```md\n" + value + "\n```"
		}
		fields = append(fields, map[string]any{"name": section.Name, "value": value})
	}
	return description, fields
}

var discordMentionRe = regexp.MustCompile(`(?i)\s*(?:<?@(&?)([0-9]+)>?|@([a-z0-9]+))`)

// discordMentions is upstream's ping_payload: the users, roles and keywords
// (everyone, here) mentioned, as allow_mentions and a pointing content line.
func discordMentions(texts ...string) map[string]any {
	parse, users, roles := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, text := range texts {
		for _, m := range discordMentionRe.FindAllStringSubmatch(text, -1) {
			switch {
			case m[3] != "":
				parse[m[3]] = true
			case m[1] != "":
				roles[m[2]] = true
			default:
				users[m[2]] = true
			}
		}
	}
	if len(parse)+len(users)+len(roles) == 0 {
		return nil
	}
	keys := func(set map[string]bool) []string {
		out := make([]string, 0, len(set))
		for key := range set {
			out = append(out, key)
		}
		sort.Strings(out)
		return out
	}
	var shown []string
	for _, value := range keys(parse) {
		shown = append(shown, "@"+value)
	}
	for _, value := range keys(roles) {
		shown = append(shown, "<@&"+value+">")
	}
	for _, value := range keys(users) {
		shown = append(shown, "<@"+value+">")
	}
	return map[string]any{
		"allow_mentions": map[string]any{"parse": keys(parse), "users": keys(users), "roles": keys(roles)},
		"content":        "👉 " + strings.Join(shown, " "),
	}
}

func (d *DiscordTarget) BuildRequest(body, title string, notifyType NotifyType) (RequestSpec, error) {
	return d.buildRequest(body, title, notifyType, nil)
}

func (d *DiscordTarget) buildRequest(body, title string, notifyType NotifyType, attachments []Attachment) (RequestSpec, error) {
	payload, err := d.buildPayload(body, title, notifyType)
	if err != nil {
		return RequestSpec{}, err
	}

	requestBody := ""
	contentType := "application/json; charset=utf-8"
	if len(attachments) > 0 {
		// With files present the payload moves into a multipart field, and
		// the generated boundary decides the content type.
		requestBody, contentType, err = discordStyleAttachmentBody(payload, attachments)
		if err != nil {
			return RequestSpec{}, err
		}
	} else {
		data, err := json.Marshal(payload)
		if err != nil {
			return RequestSpec{}, err
		}
		requestBody = string(data)
	}

	return d.specFor(requestBody, contentType)
}

func (d *DiscordTarget) specFor(requestBody, contentType string) (RequestSpec, error) {
	headers := map[string]string{
		"User-Agent":   "Apprise",
		"Accept":       "*/*",
		"Content-Type": contentType,
	}

	targetURL := fmt.Sprintf("%s/%s/%s", discordWebhookBase, d.webhookID, d.webhookToken)
	if d.threadID != "" {
		parsed, err := url.Parse(targetURL)
		if err != nil {
			return RequestSpec{}, err
		}
		query := parsed.Query()
		query.Set("thread_id", d.threadID)
		parsed.RawQuery = query.Encode()
		targetURL = parsed.String()
	}

	return RequestSpec{
		Method:  "POST",
		URL:     targetURL,
		Headers: headers,
		Body:    requestBody,
	}, nil
}

func (d *DiscordTarget) Send(body, title string, notifyType NotifyType) error {
	return d.SendWithAttachments(body, title, notifyType, nil)
}

// SendWithAttachments posts the message, then the files in a second request.
// Discord does not carry them alongside the text: the attachment post reuses
// the payload with the message content stripped out, so the body is not
// repeated under each file.
func (d *DiscordTarget) SendWithAttachments(body, title string, notifyType NotifyType, attachments []Attachment) error {
	// Upstream keeps going after a failed target; see sendOutcome.
	var outcome sendOutcome
	payloads, err := d.buildPayloads(body, title, notifyType)
	if err != nil {
		return err
	}
	for index, payload := range payloads {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		spec, err := d.specFor(string(data), "application/json; charset=utf-8")
		if err != nil {
			return err
		}
		// upstream returns at the first message or field batch that fails
		if err := d.sendTrackedRequestFor(spec, "SendWithAttachments:0", index, body, title, notifyType, attachments); err != nil {
			return err
		}
	}

	if len(attachments) == 0 {
		return outcome.err()
	}

	payload, err := d.buildPayload(body, title, notifyType)
	if err != nil {
		return err
	}
	payload["tts"] = false
	// Wait for the upload to post before continuing.
	payload["wait"] = true
	delete(payload, "content")
	delete(payload, "embeds")
	delete(payload, "allow_mentions")

	// With batching off each file is its own message, which is the legacy
	// one-per-message behavior.
	perRequest := discordMaxAttachments
	if !d.batch {
		perRequest = 1
	}

	for start := 0; start < len(attachments); start += perRequest {
		end := min(start+perRequest, len(attachments))
		requestBody, contentType, err := discordStyleAttachmentBody(payload, attachments[start:end])
		if err != nil {
			return err
		}
		spec, err := d.specFor(requestBody, contentType)
		if err != nil {
			return err
		}
		outcome.record(d.sendTrackedRequestFor(spec, "SendWithAttachments:1", body, title, notifyType, attachments))
	}

	return outcome.err()
}

func defaultImageURL(notifyType NotifyType) string {
	if strings.TrimSpace(string(notifyType)) == "" {
		notifyType = NotifyInfo
	}

	return appriseImageURL(notifyType, "256x256")
}

func normalizeDiscordFormat(raw string) string {
	format := strings.ToLower(strings.TrimSpace(raw))
	switch format {
	case "":
		return ""
	case "markdown", "md", "notifyformat.markdown":
		return "markdown"
	case "html", "notifyformat.html":
		return "html"
	case "text", "notifyformat.text":
		return "text"
	default:
		return ""
	}
}
