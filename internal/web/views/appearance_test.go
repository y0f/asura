package views

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	webfs "github.com/y0f/asura/v4/web"
)

func TestThemePresetsAreValidCodes(t *testing.T) {
	code := regexp.MustCompile(`^#[0-9a-f]{6}(,#[0-9a-f]{6}){3}$`)
	for _, preset := range themePresets {
		if !code.MatchString(preset.Code) {
			t.Errorf("%s: invalid code %q", preset.Name, preset.Code)
		}
	}
	script, err := webfs.FS.ReadFile("static/preferences.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "fallback: '"+themePresets[0].Code+"'") {
		t.Error("the default custom colours differ from the first preset")
	}
}

// Every choice on the page must be a value preferences.js accepts.
func TestAppearanceChoicesMatchPreferences(t *testing.T) {
	script, err := webfs.FS.ReadFile("static/preferences.js")
	if err != nil {
		t.Fatal(err)
	}
	doc := render(t, AppearancePage(LayoutParams{Title: "Appearance"}))
	for _, input := range elements(doc, "input") {
		name, _ := attr(input, "name")
		value, _ := attr(input, "value")
		if kind, _ := attr(input, "type"); kind != "radio" || name == "preset" {
			continue
		}
		if !regexp.MustCompile(name + `: oneOf\([^)]*'` + value + `'`).Match(script) {
			t.Errorf("preferences.js does not allow %s=%s", name, value)
		}
	}
}

func TestTimestamp(t *testing.T) {
	zone := time.FixedZone("east", 2*60*60)
	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, zone)
	for format, text := range map[string]string{
		"date":   "2026-01-02",
		"time":   "01:04 UTC",
		"minute": "Jan 2, 01:04 UTC",
		"full":   "2026-01-02 01:04:05 UTC",
	} {
		var buf bytes.Buffer
		if err := Timestamp(ts, format).Render(context.Background(), &buf); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{`datetime="2026-01-02T01:04:05Z"`, `data-format="` + format + `"`, ">" + text + "<"} {
			if !strings.Contains(buf.String(), want) {
				t.Errorf("%s: %s missing from %s", format, want, buf.String())
			}
		}
	}
}
