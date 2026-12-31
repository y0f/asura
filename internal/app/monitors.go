package app

import (
	"context"
	"fmt"

	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
)

const (
	monitorEntity  = "monitor"
	monitorMissing = "monitor not found"
)

var allMonitorRelations = storage.MonitorRelationChanges{Group: true, Proxy: true, EscalationPolicy: true, Notifications: true, Tags: true, Agents: true}

type Monitors struct{ *core }

// MonitorUpdate describes an edit of a stored monitor.
type MonitorUpdate struct {
	Monitor storage.Monitor
	// Relations names the relationships the caller submitted; the others keep
	// their current assignments.
	Relations    storage.MonitorRelationChanges
	ClearSecrets []string
	// Complete, when set, fills fields the caller did not submit from the
	// current row or rejects the edit. It runs inside the update transaction.
	Complete func(candidate, current *storage.Monitor) error
	// SecretKeys, when set, narrows which stored secrets survive a blank
	// field. The default is every secret of the monitor type.
	SecretKeys func(candidate, current *storage.Monitor) []string
}

// ApplyDefaults fills unset schedule fields from the configuration.
func (s *Monitors) ApplyDefaults(m *storage.Monitor) {
	cfg := s.Config.Monitor
	if m.Interval == 0 {
		m.Interval = int(cfg.DefaultInterval.Seconds())
	}
	if m.Timeout == 0 {
		m.Timeout = int(cfg.DefaultTimeout.Seconds())
	}
	if m.FailureThreshold == 0 {
		m.FailureThreshold = cfg.FailureThreshold
	}
	if m.SuccessThreshold == 0 {
		m.SuccessThreshold = cfg.SuccessThreshold
	}
	if m.Target == "" && (m.Type == "heartbeat" || m.Type == "manual") {
		m.Target = m.Type
	}
}

// Create stores m after applying the configured defaults. Heartbeat monitors
// also return their credential; this is the only time it is readable.
func (s *Monitors) Create(ctx context.Context, actor Actor, m *storage.Monitor) (*storage.Heartbeat, error) {
	s.ApplyDefaults(m)
	if _, err := prepareMonitorRelations(actor.Key, m, nil, allMonitorRelations); err != nil {
		return nil, inputError(err)
	}
	if err := validateMonitor(m, nil); err != nil {
		return nil, inputError(err)
	}
	options, err := monitorCreateOptions(m)
	if err != nil {
		return nil, inputError(err)
	}
	if err := s.Store.CreateMonitorWithRelations(ctx, m, options, actor.MonitorAccess("monitors.create")...); err != nil {
		return nil, StoreError(err, monitorMissing, "failed to create monitor")
	}
	s.audit.record(ctx, actor, "create", monitorEntity, m.ID, "")
	s.reloadMonitors()
	return options.Heartbeat, nil
}

func (s *Monitors) Update(ctx context.Context, actor Actor, id int64, in MonitorUpdate) (*storage.Monitor, error) {
	saved, err := s.Store.UpdateMonitorWithRelations(ctx, id, func(current *storage.Monitor) (*storage.Monitor, storage.MonitorRelationChanges, error) {
		candidate, changes, err := in.apply(id, actor, current)
		return candidate, changes, inputError(err)
	}, actor.MonitorAccess("monitors.update")...)
	if err != nil {
		return nil, StoreError(err, monitorMissing, "failed to update monitor")
	}
	checker.ClearOAuth2TokenCache(id)
	s.audit.record(ctx, actor, "update", monitorEntity, id, "")
	s.reloadMonitors()
	return saved, nil
}

func (in MonitorUpdate) apply(id int64, actor Actor, current *storage.Monitor) (*storage.Monitor, storage.MonitorRelationChanges, error) {
	candidate := in.Monitor
	candidate.ID = id
	if in.Complete != nil {
		if err := in.Complete(&candidate, current); err != nil {
			return nil, storage.MonitorRelationChanges{}, err
		}
	}
	changes, err := prepareMonitorRelations(actor.Key, &candidate, current, in.Relations)
	if err != nil {
		return nil, changes, err
	}
	if err := in.mergeSecrets(&candidate, current, actor.SuperAdmin()); err != nil {
		return nil, changes, err
	}
	return &candidate, changes, validateMonitor(&candidate, current)
}

func (in MonitorUpdate) mergeSecrets(candidate, current *storage.Monitor, canRetarget bool) error {
	if candidate.Type != current.Type {
		return nil
	}
	if _, err := validate.DecodeMonitorSettings(candidate.Type, candidate.Settings); err != nil {
		return err
	}
	keys := redact.MonitorSecretKeys[candidate.Type]
	if in.SecretKeys != nil {
		keys = in.SecretKeys(candidate, current)
	}
	return redact.MergeMonitorEdit(candidate, current, keys, stringSet(in.ClearSecrets), canRetarget)
}

func validateMonitor(m, current *storage.Monitor) error {
	if err := validate.ValidateMonitor(m); err != nil {
		return err
	}
	if err := validate.ValidateMonitorTargetChange(m, current); err != nil {
		return err
	}
	return validate.ValidateMonitorSLAChange(m, current)
}

func stringSet(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		set[value] = true
	}
	return set
}

func (s *Monitors) Delete(ctx context.Context, actor Actor, id int64) error {
	err := s.Store.DeleteMonitor(ctx, id, actor.MonitorAccess("monitors.delete")...)
	s.reloadMonitors() // Also after a failure, when part of the history may be gone.
	if err != nil {
		return StoreError(err, monitorMissing, "failed to delete monitor")
	}
	s.audit.record(ctx, actor, "delete", monitorEntity, id, "")
	return nil
}

func (s *Monitors) Pause(ctx context.Context, actor Actor, id int64) error {
	return s.setEnabled(ctx, actor, id, "pause", false)
}

func (s *Monitors) Resume(ctx context.Context, actor Actor, id int64) error {
	return s.setEnabled(ctx, actor, id, "resume", true)
}

func (s *Monitors) setEnabled(ctx context.Context, actor Actor, id int64, action string, enabled bool) error {
	if err := s.Store.SetMonitorEnabled(ctx, id, enabled, actor.MonitorAccess("monitors."+action)...); err != nil {
		return StoreError(err, monitorMissing, "failed to "+action+" monitor")
	}
	s.audit.record(ctx, actor, action, monitorEntity, id, "")
	s.reloadMonitors()
	return nil
}

// Clone copies a monitor, paused. A cloned heartbeat monitor returns its new
// credential; this is the only time it is readable.
func (s *Monitors) Clone(ctx context.Context, actor Actor, id int64) (*storage.Monitor, *storage.Heartbeat, error) {
	seed, err := monitorCreateOptions(&storage.Monitor{Type: "heartbeat"})
	if err != nil {
		return nil, nil, StoreError(err, monitorMissing, "failed to prepare monitor clone")
	}
	clone, heartbeat, err := s.Store.CloneMonitorWithRelations(ctx, id, func(source *storage.Monitor) (*storage.Monitor, storage.MonitorCreateOptions, error) {
		clone, options, err := prepareMonitorClone(actor.Key, source, seed.Heartbeat.Token)
		return clone, options, inputError(err)
	}, actor.MonitorAccess("monitors.read", "monitors.clone"), actor.MonitorAccess("monitors.clone"))
	if err != nil {
		return nil, nil, StoreError(err, monitorMissing, "failed to clone monitor")
	}
	s.audit.record(ctx, actor, "clone", monitorEntity, clone.ID, fmt.Sprintf("from=%d", id))
	s.reloadMonitors()
	return clone, heartbeat, nil
}

// CanClone previews whether Clone would accept source, whose relationships
// must be loaded. Clone repeats the checks against its transactional source.
func (s *Monitors) CanClone(actor Actor, source *storage.Monitor) bool {
	key := actor.Key
	if !key.AllowsMonitor("monitors.read", source.ID, source.GroupID) ||
		!key.AllowsMonitor("monitors.clone", source.ID, source.GroupID) ||
		!key.AllowsMonitor("monitors.clone", 0, source.GroupID) {
		return false
	}
	_, _, err := prepareMonitorClone(key, source, "")
	return err == nil
}

// ReplaceHeartbeatToken gives a heartbeat monitor a new ping token, which is
// not readable afterwards. The old one stops working at once.
func (s *Monitors) ReplaceHeartbeatToken(ctx context.Context, actor Actor, id int64) (string, error) {
	access := actor.MonitorAccess("monitors.update")
	m, err := s.Store.GetMonitor(ctx, id, access...)
	if err != nil {
		return "", StoreError(err, monitorMissing, "failed to load monitor")
	}
	if m.Type != "heartbeat" {
		return "", InvalidInput("only heartbeat monitors have a ping token")
	}
	token, err := s.Store.ReplaceHeartbeatToken(ctx, id, access...)
	if err != nil {
		return "", StoreError(err, monitorMissing, "failed to replace ping token")
	}
	s.audit.record(ctx, actor, "replace_token", monitorEntity, id, "")
	return token, nil
}

// SetStatus records a status reported by hand for a manual monitor.
func (s *Monitors) SetStatus(ctx context.Context, actor Actor, id int64, status, message string) error {
	if status != "up" && status != "down" && status != "degraded" {
		return InvalidInput("status must be one of: up, down, degraded")
	}
	access := actor.MonitorAccess("monitors.status")
	m, err := s.Store.GetMonitor(ctx, id, access...)
	if err != nil {
		return StoreError(err, monitorMissing, "failed to load monitor")
	}
	if m.Type != "manual" {
		return InvalidInput("status can only be set on manual monitors")
	}
	if s.Pipeline == nil {
		return unavailable("monitoring is unavailable")
	}
	if err := s.Pipeline.ProcessManualStatus(ctx, m, status, message, access...); err != nil {
		return StoreError(err, monitorMissing, "failed to set monitor status")
	}
	s.audit.record(ctx, actor, "set_status", monitorEntity, id, status)
	return nil
}
