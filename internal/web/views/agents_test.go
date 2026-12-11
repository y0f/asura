package views

import "testing"

func TestAgentRunCommand(t *testing.T) {
	for server, want := range map[string]string{
		"https://status.example.com": "ASURA_AGENT_TOKEN=secret ./asura-agent-linux-amd64 --server https://status.example.com",
		"http://192.0.2.1:8090":      "ASURA_AGENT_TOKEN=secret ./asura-agent-linux-amd64 --server http://192.0.2.1:8090 --insecure-http",
	} {
		if got := (AgentListParams{ServerURL: server}).runCommand("secret"); got != want {
			t.Errorf("run command = %q, want %q", got, want)
		}
	}
}
