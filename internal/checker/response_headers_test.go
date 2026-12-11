package checker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/model"
)

func TestChecksRefuseHugeResponseHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Evil", strings.Repeat("x", 1<<20))
	}))
	defer server.Close()
	steps, _ := json.Marshal(model.MultiStepHTTPSettings{Steps: []model.HTTPStep{{URL: server.URL}}})
	for _, tc := range []struct {
		checker Checker
		monitor model.Monitor
	}{
		{&HTTPChecker{AllowPrivate: true}, model.Monitor{Target: server.URL}},
		{&HTTPMultiChecker{AllowPrivate: true}, model.Monitor{Settings: steps}},
		{&WebSocketChecker{AllowPrivate: true}, model.Monitor{Target: strings.Replace(server.URL, "http", "ws", 1)}},
	} {
		tc.monitor.Timeout = 5
		result, err := tc.checker.Check(context.Background(), &tc.monitor)
		if err != nil || !strings.Contains(result.Message, fmt.Sprintf("headers exceeded %d bytes", maxResponseHeaderBytes)) {
			t.Errorf("%s: %+v %v", tc.checker.Type(), result, err)
		}
	}
}
