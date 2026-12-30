package views

import (
	"testing"

	"golang.org/x/net/html"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestCreatedAgentShowsItsTokenAndCommands(t *testing.T) {
	for server, flags := range map[string]string{
		"https://status.example.com": "--server https://status.example.com",
		"http://192.0.2.1:8090":      "--server http://192.0.2.1:8090 --insecure-http",
	} {
		doc := render(t, AgentListPage(AgentListParams{ServerURL: server, Revealed: &storage.Agent{Name: "eu", Token: "secret"}}))
		got := map[string]string{}
		for n := range doc.Descendants() {
			if n.Type == html.ElementNode && n.Data == "input" {
				id, _ := attr(n, "id")
				got[id], _ = attr(n, "value")
			}
		}
		for id, want := range map[string]string{
			"agent-command":       "ASURA_AGENT_TOKEN=secret ./asura-agent-linux-amd64 " + flags,
			"agent-command-arm64": "ASURA_AGENT_TOKEN=secret ./asura-agent-linux-arm64 " + flags,
			"agent-token":         "secret",
		} {
			if got[id] != want {
				t.Errorf("%s = %q, want %q", id, got[id], want)
			}
		}
	}
}
