package views

import (
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
	"golang.org/x/net/html"
)

func TestLongTextsOpen(t *testing.T) {
	message := "Get \"https://example.com/health\": dial tcp 192.0.2.1:443: connect: connection refused"
	diff := " {\n-  \"status\": \"ok\"\n+  \"status\": \"degraded\"\n }\n"
	monitor := render(t, MonitorDetailPage(MonitorDetailParams{
		LayoutParams: testLayout("API", true),
		Monitor:      fixtureMonitor(),
		Checks:       &storage.PaginatedResult{Data: []*storage.CheckResult{{ID: 7, Message: message}, {ID: 6, Message: "HTTP 200"}}},
		Changes:      &storage.PaginatedResult{Data: []*storage.ContentChange{{ID: 3, Diff: diff}, {ID: 2, Diff: "@@ content changed (6000 lines -> 6010 lines) @@\n"}, {ID: 1, Diff: " same\n text\n"}}},
	}))
	audit := render(t, AuditLogPage(AuditLogParams{
		LayoutParams: testLayout("Audit log", true),
		Result:       &storage.PaginatedResult{Data: []*storage.AuditEntry{{ID: 9, Detail: message}, {ID: 8, Detail: "critical"}}},
	}))

	for _, tc := range []struct {
		page           *html.Node
		id, line, text string
	}{
		{monitor, "check-7", message, message},
		{monitor, "change-3", `-  "status": "ok" +  "status": "degraded"`, diff},
		{monitor, "change-1", " same\n text\n", " same\n text\n"},
		{audit, "audit-9", message, message},
	} {
		details := withID(tc.page, "details", tc.id)
		if details == nil {
			t.Errorf("%s cannot be opened", tc.id)
			continue
		}
		if got := details.FirstChild.FirstChild.Data; got != tc.line {
			t.Errorf("%s: line = %q, want %q", tc.id, got, tc.line)
		}
		if got := details.LastChild.FirstChild.Data; got != tc.text {
			t.Errorf("%s: text = %q, want %q", tc.id, got, tc.text)
		}
	}
	for id, page := range map[string]*html.Node{"check-6": monitor, "change-2": monitor, "audit-8": audit} {
		if withID(page, "details", id) != nil {
			t.Errorf("%s is short and has nothing to open", id)
		}
	}
	if text := textOf(monitor) + textOf(audit); !strings.Contains(text, "HTTP 200") || !strings.Contains(text, "6010 lines") || !strings.Contains(text, "critical") {
		t.Error("a short text is missing")
	}
}

func withID(page *html.Node, tag, id string) *html.Node {
	for _, element := range elements(page, tag) {
		if got, _ := attr(element, "id"); got == id {
			return element
		}
	}
	return nil
}
