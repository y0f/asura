package checker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/y0f/asura/v4/internal/model"
)

func TestTraceResponseIsNotKept(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.Header.Write(w)
	}))
	defer server.Close()
	for method, kept := range map[string]bool{"GET": true, "TRACE": false, "TRACK": false} {
		m := &model.Monitor{Type: "http", Target: server.URL, Timeout: 5,
			Settings: json.RawMessage(`{"method":"` + method + `","headers":{"X-Token":"saved"}}`)}
		result, err := (&HTTPChecker{AllowPrivate: true}).Check(t.Context(), m)
		if err != nil || result.Status != "up" {
			t.Fatalf("%s: %+v, %v", method, result, err)
		}
		if (result.Body != "") != kept {
			t.Errorf("%s: body %q", method, result.Body)
		}
	}
}
