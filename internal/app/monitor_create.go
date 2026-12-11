package app

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
)

// monitorCreateOptions prepares a one-time credential before opening a writer
// transaction. Only the successful create response may reveal the plain token.
func monitorCreateOptions(m *storage.Monitor) (storage.MonitorCreateOptions, error) {
	options := storage.MonitorCreateOptions{}
	if m.Type != "heartbeat" {
		return options, nil
	}
	grace, err := storage.HeartbeatGrace(m.Settings)
	if err != nil {
		return options, err
	}
	var token [16]byte
	if _, err := io.ReadFull(rand.Reader, token[:]); err != nil {
		return options, fmt.Errorf("generate heartbeat credential: %w", err)
	}
	options.Heartbeat = &storage.Heartbeat{Token: hex.EncodeToString(token[:]), Grace: grace, Status: "pending"}
	return options, nil
}

// copyName shortens name where needed: a monitor whose name is too long cannot
// be saved again.
func copyName(name string) string {
	const suffix = " (copy)"
	if runes := []rune(name); len(runes) > validate.MaxName-len(suffix) {
		name = string(runes[:validate.MaxName-len(suffix)])
	}
	return name + suffix
}

// prepareMonitorClone uses the current transactional source and a credential
// generated beforehand. Cloning does not implicitly delegate related resources.
func prepareMonitorClone(key *config.APIKeyConfig, source *storage.Monitor, token string) (*storage.Monitor, storage.MonitorCreateOptions, error) {
	clone := *source
	clone.ID, clone.Name, clone.Enabled = 0, copyName(source.Name), false
	clone.AgentEnabled = source.AgentEnabled && len(source.AgentIDs) > 0
	options := storage.MonitorCreateOptions{}
	_, err := prepareMonitorRelations(key, &clone, nil, storage.MonitorRelationChanges{Group: true, Proxy: true, EscalationPolicy: true, Notifications: true, Tags: true, Agents: true})
	if err != nil {
		return nil, options, err
	}
	if clone.Type == "heartbeat" {
		grace, err := storage.HeartbeatGrace(clone.Settings)
		if err != nil {
			return nil, options, err
		}
		options.Heartbeat = &storage.Heartbeat{Token: token, Grace: grace, Status: "pending"}
	}
	return &clone, options, nil
}
