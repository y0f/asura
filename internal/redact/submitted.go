package redact

import (
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Submitted blanks the credentials in settings that a visitor typed, so that a
// rejected form can show the rest again. It returns the keys it blanked.
// Every header counts as a credential, because header names are free.
func Submitted(settings json.RawMessage) (json.RawMessage, []string) {
	var object map[string]any
	if json.Unmarshal(settings, &object) != nil {
		return nil, nil
	}
	var blanked []string
	clean := submittedValue(object, &blanked)
	if len(blanked) == 0 {
		return settings, nil
	}
	out, err := json.MarshalIndent(clean, "", "  ")
	if err != nil {
		return nil, nil
	}
	slices.Sort(blanked)
	return out, slices.Compact(blanked)
}

func submittedValue(value any, blanked *[]string) any {
	switch value := value.(type) {
	case map[string]any:
		for key, item := range value {
			headers, ok := item.(map[string]any)
			switch {
			case ok && key == "headers":
				for name, value := range headers {
					if value != "" {
						headers[name] = ""
						*blanked = append(*blanked, key)
					}
				}
			case secretKey(key) && item != nil && item != "":
				value[key] = ""
				*blanked = append(*blanked, key)
			default:
				value[key] = submittedValue(item, blanked)
			}
		}
	case []any:
		for i, item := range value {
			value[i] = submittedValue(item, blanked)
		}
	case string:
		if safe := SubmittedURL(value); safe != value {
			*blanked = append(*blanked, "url")
			return safe
		}
	}
	return value
}

// secretKey leaves out "url": a secret of a webhook channel, but the address
// of a monitor's step.
func secretKey(key string) bool {
	return key != "url" && (slices.Contains(allMonitorSecretKeys, key) || slices.Contains(allNotificationSecretKeys, key))
}

// SubmittedText is Submitted for text that is not valid JSON.
func SubmittedText(text string) (string, []string) {
	var blanked []string
	text = blankHeaders(text, &blanked)
	clean := submittedSecret.ReplaceAllStringFunc(text, func(match string) string {
		groups := submittedSecret.FindStringSubmatch(match)
		blanked = append(blanked, strings.ToLower(groups[2]))
		return groups[1] + `""`
	})
	slices.Sort(blanked)
	return clean, slices.Compact(blanked)
}

var submittedHeaders = regexp.MustCompile(`(?i)["']?\bheaders["']?\s*[:=]\s*`)

// blankHeaders empties the headers in text that is not valid JSON, because
// any of them may hold a credential.
func blankHeaders(text string, blanked *[]string) string {
	var clean strings.Builder
	for {
		match := submittedHeaders.FindStringIndex(text)
		if match == nil {
			clean.WriteString(text)
			return clean.String()
		}
		clean.WriteString(text[:match[1]])
		text = text[match[1]:]
		if end := objectEnd(text); strings.Trim(text[:end], "{} \t\r\n") != "" {
			clean.WriteString("{}")
			*blanked = append(*blanked, "headers")
			text = text[end:]
		}
	}
}

// objectEnd is the length of the flat object at the start of text. Without a
// closing brace outside a string it is all of text. A string ends with its
// line, as its closing quote may be missing.
func objectEnd(text string) int {
	quoted, escaped := false, false
	for i, r := range text {
		switch {
		case escaped:
			escaped = false
		case r == '\\':
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == '\n':
			quoted = false
		case r == '}' && !quoted:
			return i + 1
		}
	}
	return len(text)
}

// submittedSecret also matches a value whose closing quote is missing.
var submittedSecret = regexp.MustCompile(`(?i)(["']?\b(` + strings.Join(submittedKeys(), "|") + `)["']?\s*[:=]\s*)("(?:[^"\\]|\\.)*"?|[^\s,}]+)`)

func submittedKeys() []string {
	return slices.Concat([]string{"authorization", "proxy-authorization", "cookie", "x-api-key"}, allMonitorSecretKeys, allNotificationSecretKeys)
}

// SubmittedURL drops the user name and password from a URL.
func SubmittedURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}
