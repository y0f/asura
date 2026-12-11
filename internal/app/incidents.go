package app

import (
	"context"

	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/storage"
)

const incidentEntity = "incident"

type Incidents struct{ *core }

func (s *Incidents) Acknowledge(ctx context.Context, actor Actor, id int64) (*storage.Incident, error) {
	return s.transition(ctx, actor, id, "acknowledge")
}

func (s *Incidents) Resolve(ctx context.Context, actor Actor, id int64) (*storage.Incident, error) {
	return s.transition(ctx, actor, id, "resolve")
}

func (s *Incidents) transition(ctx context.Context, actor Actor, id int64, action string) (*storage.Incident, error) {
	inc, err := s.Store.TransitionIncident(ctx, id, storage.IncidentTransition{Action: action, Actor: actor.Name()}, actor.MonitorAccess("incidents."+action)...)
	if err != nil {
		return nil, incidentError(err)
	}
	s.audit.record(ctx, actor, action, incidentEntity, id, "")
	return inc, nil
}

func (s *Incidents) SetSeverity(ctx context.Context, actor Actor, id int64, severity string) (*storage.Incident, error) {
	if !incident.ValidSeverity(severity) {
		return nil, InvalidInput("severity must be one of: critical, major, minor, warning")
	}
	inc, err := s.Store.TransitionIncident(ctx, id, storage.IncidentTransition{Action: "severity", Actor: actor.Name(), Severity: severity}, actor.MonitorAccess("incidents.severity")...)
	if err != nil {
		return nil, incidentError(err)
	}
	s.audit.record(ctx, actor, "set_severity", incidentEntity, id, severity)
	return inc, nil
}

func (s *Incidents) Delete(ctx context.Context, actor Actor, id int64) error {
	if err := s.Store.DeleteIncident(ctx, id, actor.MonitorAccess("incidents.delete")...); err != nil {
		return incidentError(err)
	}
	s.audit.record(ctx, actor, "delete", incidentEntity, id, "")
	return nil
}

func incidentError(err error) error {
	return StoreError(err, "incident not found", "failed to process incident")
}
