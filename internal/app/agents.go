package app

import (
	"context"
	"fmt"

	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
)

const (
	agentEntity  = "agent"
	agentMissing = "agent not found"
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
