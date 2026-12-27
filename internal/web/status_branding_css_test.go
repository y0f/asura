package web

import (
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestSavedCSSIsSanitizedWhenShown(t *testing.T) {
	h, _ := storeHandler(t)
	page := &storage.StatusPage{CustomCSS: `.x { color: red; background: image-set("https://images.example/a" 1x) }`}
	safe, _ := h.publicStatusBranding(page)
	if strings.Contains(safe.CustomCSS, "images.example") || !strings.Contains(safe.CustomCSS, "color: red") {
		t.Errorf("shown as %q", safe.CustomCSS)
	}
}
