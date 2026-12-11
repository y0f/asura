package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/y0f/asura/v4/internal/storage"
)

const (
	configurationEntity    = "config"
	configurationForbidden = "configuration transfer requires super admin access"
)

type Configuration struct{ *core }

type ImportStats = storage.ConfigurationImportResult

// ImportRequest carries an uploaded configuration. Mode is "merge" (the
// default) or "replace"; AgentMapping lists source:destination agent IDs.
type ImportRequest struct {
	Body         io.Reader
	Mode         string
	AgentMapping string
}

// Authorize reports whether actor may transfer configurations, so a transport
// can reject an upload before reading it.
func (s *Configuration) Authorize(actor Actor) error {
	if !actor.SuperAdmin() {
		return forbidden(configurationForbidden)
	}
	return nil
}

// Export returns the complete configuration as JSON. A redacted export is for
// sharing and cannot be imported.
func (s *Configuration) Export(ctx context.Context, actor Actor, redacted bool) ([]byte, error) {
	if err := s.Authorize(actor); err != nil {
		return nil, err
	}
	snapshot, err := s.Store.SnapshotConfiguration(ctx)
	if err != nil {
		return nil, StoreError(err, "", "failed to read complete configuration")
	}
	body, err := encodeConfiguration(configurationFile(snapshot, redacted))
	if err != nil {
		return nil, err
	}
	s.audit.record(ctx, actor, "export", configurationEntity, 0, "")
	return body, nil
}

func encodeConfiguration(file *ConfigurationFile) ([]byte, error) {
	body, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return nil, &Error{Kind: Internal, Message: "failed to encode complete configuration", Err: err}
	}
	if int64(len(body)) > MaxConfigurationBytes {
		return nil, &Error{Kind: Unprocessable, Message: "invalid configuration: portable configuration exceeds 32 MiB; use a full database backup"}
	}
	return body, nil
}

// Import applies a configuration file completely or not at all.
func (s *Configuration) Import(ctx context.Context, actor Actor, in ImportRequest) (*ImportStats, error) {
	if err := s.Authorize(actor); err != nil {
		return nil, err
	}
	if in.Mode == "" {
		in.Mode = "merge"
	}
	if in.Mode != "merge" && in.Mode != "replace" {
		return nil, InvalidInput("mode must be merge or replace")
	}
	agentIDs, err := parseConfigurationAgentMapping(in.AgentMapping)
	if err != nil {
		return nil, inputError(err)
	}
	data, err := decodeConfiguration(in.Body)
	if err != nil {
		return nil, inputError(err)
	}
	stats, err := s.Store.ApplyConfiguration(ctx, data, storage.ConfigurationImportOptions{
		Mode: in.Mode, AgentIDs: agentIDs, Validate: validateImportedConfiguration,
	})
	if err != nil {
		return nil, StoreError(err, "", "configuration import failed; no changes were saved")
	}
	s.reloadMonitors()
	s.statusPagesChanged()
	s.audit.record(ctx, actor, "import", configurationEntity, 0, fmt.Sprintf("mode=%s", in.Mode))
	return stats, nil
}
