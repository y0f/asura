package escalation

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/storage"
)

// minRepeatInterval is the shortest pause before a repeating policy restarts
// its chain. Without it, a first step with delay 0 re-pages on every tick.
const minRepeatInterval = 5 * time.Minute

// repeatDelay is how long a repeating policy waits after its last step before
// firing first again.
func repeatDelay(first *storage.EscalationPolicyStep) time.Duration {
	return max(time.Duration(first.DelayMinutes)*time.Minute, minRepeatInterval)
}

// Runner periodically checks for pending escalation steps and queues their notifications.
type Runner struct {
	store    storage.Store
	logger   *slog.Logger
	interval time.Duration
}

// NewRunner creates a new escalation runner.
func NewRunner(store storage.Store, logger *slog.Logger) *Runner {
	return &Runner{
		store:    store,
		logger:   logger,
		interval: 30 * time.Second,
	}
}

// Start launches the background ticker goroutine.
func (r *Runner) Start(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.Tick(ctx)
		}
	}
}

// Tick processes all pending escalation states. Exported for testing.
func (r *Runner) Tick(ctx context.Context) {
	states, err := r.store.ListPendingEscalationStates(ctx, time.Now())
	if err != nil {
		r.logger.Error("escalation: list pending states", "error", err)
		return
	}
	for _, state := range states {
		r.processState(ctx, state)
	}
}

func (r *Runner) processState(ctx context.Context, state *storage.EscalationState) {
	inc, err := r.store.GetIncident(ctx, state.IncidentID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			r.deleteState(ctx, state.IncidentID)
		} else {
			r.logger.Error("escalation: get incident", "error", err, "incident_id", state.IncidentID)
		}
		return
	}

	if inc.Status == incident.StatusAcknowledged || inc.Status == incident.StatusResolved {
		r.deleteState(ctx, state.IncidentID)
		return
	}

	policy, err := r.store.GetEscalationPolicy(ctx, state.PolicyID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			r.deleteState(ctx, state.IncidentID)
		} else {
			r.logger.Error("escalation: get policy", "error", err, "policy_id", state.PolicyID)
		}
		return
	}

	if !policy.Enabled {
		r.deleteState(ctx, state.IncidentID)
		return
	}

	steps := policy.Steps

	current := state.CurrentStep
	if current >= len(steps) {
		if policy.Repeat && len(steps) > 0 {
			current = 0
		} else {
			r.deleteState(ctx, state.IncidentID)
			return
		}
	}

	// Hold the step while the monitor is in maintenance, like every other
	// notification; it fires on the first tick after the window ends.
	if inMaint, err := r.store.IsMonitorInMaintenance(ctx, inc.MonitorID, time.Now()); err != nil {
		r.logger.Error("escalation: check maintenance", "error", err, "monitor_id", inc.MonitorID)
		return
	} else if inMaint {
		return
	}

	step := steps[current]
	alert := storage.EscalationStepAlert{
		Number: current + 1, Total: len(steps),
		ChannelIDs: step.NotificationChannelIDs, MinSeverity: step.MinSeverity,
	}
	fired, err := r.store.AdvanceEscalation(ctx, state, nextState(policy, current, time.Now()), alert)
	if err != nil {
		r.logger.Error("escalation: fire step", "incident_id", inc.ID, "error", err)
		return
	}
	if fired {
		r.logger.Info("escalation step fired",
			"incident_id", state.IncidentID,
			"policy_id", state.PolicyID,
			"step", alert.Number,
			"total_steps", alert.Total,
		)
	}
}

// nextState schedules what follows step current, or returns nil after the last
// step of a policy that does not repeat.
func nextState(policy *storage.EscalationPolicy, current int, now time.Time) *storage.EscalationState {
	next := current + 1
	if next < len(policy.Steps) {
		delay := time.Duration(policy.Steps[next].DelayMinutes) * time.Minute
		return &storage.EscalationState{CurrentStep: next, NextFireAt: now.Add(delay)}
	}
	if !policy.Repeat {
		return nil
	}
	return &storage.EscalationState{NextFireAt: now.Add(repeatDelay(policy.Steps[0]))}
}

func (r *Runner) deleteState(ctx context.Context, incidentID int64) {
	if err := r.store.DeleteEscalationStateByIncident(ctx, incidentID); err != nil {
		r.logger.Error("escalation: delete state", "error", err, "incident_id", incidentID)
	}
}

// StartEscalation starts the monitor's escalation policy, if it has a usable
// one, for a new incident.
func StartEscalation(ctx context.Context, store storage.Store, mon *storage.Monitor, incidentID int64) error {
	var state *storage.EscalationState
	if mon.EscalationPolicyID != nil {
		policy, err := store.GetEscalationPolicy(ctx, *mon.EscalationPolicyID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && policy.Enabled && len(policy.Steps) > 0 {
			state = &storage.EscalationState{
				PolicyID:   policy.ID,
				NextFireAt: time.Now().Add(time.Duration(policy.Steps[0].DelayMinutes) * time.Minute),
			}
		}
	}
	return store.PrepareIncidentEscalation(ctx, incidentID, state)
}
