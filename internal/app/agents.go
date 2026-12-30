package app

import (
	"context"
	"fmt"

	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
)

const (
	agentEntity  = "agent"
	agentMissing = "agent not found"
)

// Whoever holds the token of an agent receives what its monitors send, like an
// agent that is newly assigned to them.
var (
	errAgentMonitors    = forbidden("replacing the token of this agent requires monitors.update and monitors.assign on every monitor assigned to it")
	errAgentCredentials = InvalidInput("only a super administrator can replace the token of this agent, because monitors with saved credentials or a hidden URL path are assigned to it")
)

type Agents struct{ *core }

// Create registers an enabled agent and fills in its token, which is not
// readable afterwards.
func (s *Agents) Create(ctx context.Context, actor Actor, agent *storage.Agent) error {
	if err := validate.ValidateAgent(agent); err != nil {
		return inputError(err)
	}
	agent.Enabled = true
	if err := s.Store.CreateAgent(ctx, agent); err != nil {
		return StoreError(err, agentMissing, "failed to create agent")
	}
	s.audit.record(ctx, actor, "create", agentEntity, agent.ID, agent.Name)
	return nil
}

// Update changes the name and location of an agent and fills in the rest.
func (s *Agents) Update(ctx context.Context, actor Actor, agent *storage.Agent) error {
	if err := validate.ValidateAgent(agent); err != nil {
		return inputError(err)
	}
	if err := s.Store.UpdateAgent(ctx, agent); err != nil {
		return StoreError(err, agentMissing, "failed to update agent")
	}
	s.audit.record(ctx, actor, "update", agentEntity, agent.ID, agent.Name)
	return nil
}

// ReplaceToken gives an agent a new token, which is not readable afterwards.
// The old one stops working at once.
func (s *Agents) ReplaceToken(ctx context.Context, actor Actor, id int64) (*storage.Agent, error) {
	var mayReplace func(*storage.Monitor) error
	if !actor.SuperAdmin() {
		mayReplace = func(m *storage.Monitor) error {
			if !actor.Key.AllowsMonitor("monitors.update", m.ID, m.GroupID) || !actor.Key.AllowsMonitor("monitors.assign", m.ID, m.GroupID) {
				return errAgentMonitors
			}
			if m.AgentEnabled && redact.HoldsAgentCredentials(m) {
				return errAgentCredentials
			}
			return nil
		}
	}
	agent, err := s.Store.ReplaceAgentToken(ctx, id, mayReplace)
	if err != nil {
		return nil, StoreError(err, agentMissing, "failed to replace agent token")
	}
	s.audit.record(ctx, actor, "replace_token", agentEntity, id, agent.Name)
	return agent, nil
}

// Delete removes an agent and returns the monitors that no longer run on any
// agent because it was their only one.
func (s *Agents) Delete(ctx context.Context, actor Actor, id int64) ([]int64, error) {
	disabled, err := s.Store.DeleteAgent(ctx, id)
	if err != nil {
		return nil, StoreError(err, agentMissing, "failed to delete agent")
	}
	s.reloadMonitors()
	s.audit.record(ctx, actor, "delete", agentEntity, id, "")
	for _, monitorID := range disabled {
		s.Logger.Warn("monitor disabled for agents: its only assigned agent was deleted", "monitor_id", monitorID, "agent_id", id)
		s.audit.record(ctx, actor, "update", monitorEntity, monitorID, fmt.Sprintf("agent checks disabled: only assigned agent %d was deleted", id))
	}
	return disabled, nil
}
