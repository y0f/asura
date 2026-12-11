package app

import (
	"context"

	"github.com/y0f/asura/v4/internal/storage"
)

const (
	escalationEntity  = "escalation_policy"
	escalationMissing = "escalation policy not found"
)

type Escalations struct{ *core }

func (s *Escalations) Create(ctx context.Context, actor Actor, in EscalationPolicyInput) (*storage.EscalationPolicy, error) {
	return s.save(ctx, actor, 0, "create", in)
}

func (s *Escalations) Update(ctx context.Context, actor Actor, id int64, in EscalationPolicyInput) (*storage.EscalationPolicy, error) {
	return s.save(ctx, actor, id, "update", in)
}

func (s *Escalations) save(ctx context.Context, actor Actor, id int64, action string, in EscalationPolicyInput) (*storage.EscalationPolicy, error) {
	policy, err := s.Store.SaveEscalationPolicy(ctx, id, func(current *storage.EscalationPolicy) (*storage.EscalationPolicy, error) {
		next, err := in.apply(current, actor.Can("notifications.read"))
		return next, inputError(err)
	})
	if err != nil {
		return nil, StoreError(err, escalationMissing, "failed to save escalation policy")
	}
	s.audit.record(ctx, actor, action, escalationEntity, policy.ID, "")
	return policy, nil
}

func (s *Escalations) Delete(ctx context.Context, actor Actor, id int64) error {
	if err := s.Store.DeleteEscalationPolicy(ctx, id); err != nil {
		return StoreError(err, escalationMissing, "failed to delete escalation policy")
	}
	s.audit.record(ctx, actor, "delete", escalationEntity, id, "")
	return nil
}
