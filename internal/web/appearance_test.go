package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
)

func TestAppearanceNeedsNoPermission(t *testing.T) {
	h := testWebHandler(t)
	r := httptest.NewRequest(http.MethodGet, "/settings/appearance", nil)
	r = r.WithContext(context.WithValue(r.Context(), httputil.CtxKeyAPIKey, &config.APIKeyConfig{}))
	w := httptest.NewRecorder()
	h.Appearance(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `name="theme"`) {
		t.Fatalf("appearance page did not render: %d", w.Code)
	}
}
