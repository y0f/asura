package redact

import (
	"strings"
	"testing"
)

func TestSubmittedTextBlanksCredentialsInBrokenJSON(t *testing.T) {
	for _, text := range []string{
		`{"bearer_token":"secret"`, `{"bearer_token": "sec\"secret", "kept":`, `{"bearer_token":"secret`,
		`{bearer_token: secret, "kept":1`, `{'bearer_token': 'secret'`, `{"headers":{"Authorization":"secret"`,
		`{"headers":{"X-Custom": "secret", "X-Other": "a}secret"}, "kept":`,
		`{"headers": {"X-Custom": "secret, "X-Other": "secret"`,
		"{\"steps\":[{\"headers\":{\n\"X-A\": \"secret,\n\"X-B\": \"secret\"\n}},{\"headers\":{\"X-C\":\"secret\"}",
		"{\n  \"headers\": {\"Cookie\": \"secret\"},\n",
	} {
		if clean, blanked := SubmittedText(text); strings.Contains(clean, "secret") || len(blanked) != 1 {
			t.Errorf("%s: got %s, blanked %v", text, clean, blanked)
		}
	}
	if clean, _ := SubmittedText(`{"headers": {"X-Custom": "secret"}, "body": "kept"`); clean != `{"headers": {}, "body": "kept"` {
		t.Errorf("the rest of the settings is lost: %s", clean)
	}
	const harmless = `{"method":"GET","auth_method":"bearer","headers":{}`
	if clean, blanked := SubmittedText(harmless); clean != harmless || blanked != nil {
		t.Errorf("harmless text became %s, blanked %v", clean, blanked)
	}
}
