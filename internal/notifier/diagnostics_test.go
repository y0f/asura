package notifier

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestRedactPayloadDoesNotExportDiagnostics(t *testing.T) {
	payload := &Payload{EventType: "content.changed",
		Incident: &storage.Incident{ID: 1, Cause: "private-check-error"},
		Monitor:  &storage.Monitor{ID: 2, Type: "http", Assertions: json.RawMessage(`{"private":"assertion"}`)},
		Change:   &storage.ContentChange{ID: 3, MonitorID: 2, Diff: "private-diff", OldHash: "private-hash", NewHash: "private-hash", OldBody: "private-body", NewBody: "private-body"},
	}
	projected := redactPayload(payload)
	encoded, err := json.Marshal(projected)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "private") || projected.Change.ID != 3 || projected.Change.MonitorID != 2 || projected.Incident.ID != 1 {
		t.Fatalf("automatic notification leaked diagnostics or lost references: %s", encoded)
	}
	if payload.Incident.Cause != "private-check-error" || payload.Change.Diff != "private-diff" || len(payload.Monitor.Assertions) == 0 {
		t.Fatal("safe delivery changed stored diagnostic data")
	}
}
