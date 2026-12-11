package app

import (
	"context"
	"slices"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
)

const (
	rotationEntity  = "on_call_rotation"
	rotationMissing = "rotation not found"
)

type OnCall struct{ *core }

func (s *OnCall) Create(ctx context.Context, actor Actor, rotation *storage.OnCallRotation) error {
	if err := authorizeNewRotation(actor, rotation, time.Now()); err != nil {
		return err
	}
	if err := validate.ValidateOnCallRotation(rotation); err != nil {
		return inputError(err)
	}
	if err := s.Store.CreateOnCallRotation(ctx, rotation); err != nil {
		return StoreError(err, rotationMissing, "failed to save rotation")
	}
	s.audit.record(ctx, actor, "create", rotationEntity, rotation.ID, rotation.Name)
	return nil
}

func authorizeNewRotation(actor Actor, rotation *storage.OnCallRotation, now time.Time) error {
	switch {
	case !actor.Can("notifications.read"):
		return forbidden("notification read access is required to assign channels")
	case len(rotation.ChannelIDs) == 0:
		return InvalidInput("at least one channel is required")
	case rotation.Period != "daily" && rotation.Period != "weekly":
		return InvalidInput("period must be daily or weekly")
	case (rotation.OverrideChannelID != nil || rotation.OverrideUntil != nil) && !actor.Can("on_call.override"):
		return forbidden("on-call override permission is required")
	case rotation.OverrideUntil != nil && !rotation.OverrideUntil.After(now):
		return InvalidInput("override expiry must be in the future")
	}
	return nil
}

// Update applies patch to the current rotation inside the update transaction
// and authorizes what it changed. An error from patch rejects the edit
// as malformed.
func (s *OnCall) Update(ctx context.Context, actor Actor, id int64, patch func(*storage.OnCallRotation) error) (*storage.OnCallRotation, error) {
	rotation, err := s.Store.UpdateOnCallRotation(ctx, id, func(rotation *storage.OnCallRotation) error {
		before := snapshotRotation(rotation)
		if err := patch(rotation); err != nil {
			return storage.ErrInvalidRotation
		}
		if err := before.authorizeChange(actor, rotation, time.Now()); err != nil {
			return err
		}
		return inputError(validate.ValidateOnCallRotation(rotation))
	})
	if err != nil {
		return nil, StoreError(err, rotationMissing, "failed to save rotation")
	}
	s.audit.record(ctx, actor, "update", rotationEntity, id, rotation.Name)
	return rotation, nil
}

type rotationSnapshot struct {
	channels        []int64
	overrideChannel int64
	overrideUntil   time.Time
}

func snapshotRotation(rotation *storage.OnCallRotation) rotationSnapshot {
	s := rotationSnapshot{channels: slices.Clone(rotation.ChannelIDs)}
	if rotation.OverrideChannelID != nil {
		s.overrideChannel = *rotation.OverrideChannelID
	}
	if rotation.OverrideUntil != nil {
		s.overrideUntil = *rotation.OverrideUntil
	}
	return s
}

func (before rotationSnapshot) authorizeChange(actor Actor, rotation *storage.OnCallRotation, now time.Time) error {
	denied := forbidden("on-call assignment or override permission is required")
	after := snapshotRotation(rotation)
	if !slices.Equal(before.channels, after.channels) && !actor.Can("notifications.read") {
		return denied
	}
	if before.overrideChannel == after.overrideChannel && before.overrideUntil.Equal(after.overrideUntil) {
		return nil
	}
	if !actor.Can("on_call.override") || (rotation.OverrideChannelID != nil && !actor.Can("notifications.read")) {
		return denied
	}
	if rotation.OverrideUntil != nil && !rotation.OverrideUntil.After(now) {
		return storage.ErrInvalidRotation
	}
	return nil
}

// Override puts channelID on call until the given time; nil clears it.
func (s *OnCall) Override(ctx context.Context, actor Actor, id int64, channelID *int64, until *time.Time) (*storage.OnCallRotation, error) {
	if channelID != nil && !actor.Can("notifications.read") {
		return nil, forbidden("on-call assignment or override permission is required")
	}
	if until != nil && !until.After(time.Now()) {
		return nil, InvalidInput("override expiry must be in the future")
	}
	rotation, err := s.Store.UpdateOnCallRotation(ctx, id, func(rotation *storage.OnCallRotation) error {
		rotation.OverrideChannelID, rotation.OverrideUntil = channelID, until
		return nil
	})
	if err != nil {
		return nil, StoreError(err, rotationMissing, "failed to save rotation")
	}
	s.audit.record(ctx, actor, "override", rotationEntity, id, "")
	return rotation, nil
}

func (s *OnCall) Delete(ctx context.Context, actor Actor, id int64) error {
	if err := s.Store.DeleteOnCallRotation(ctx, id); err != nil {
		return StoreError(err, rotationMissing, "failed to delete rotation")
	}
	s.audit.record(ctx, actor, "delete", rotationEntity, id, "")
	return nil
}
