package app

import (
	"context"
	"errors"

	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
)

const (
	notificationEntity  = "notification_channel"
	notificationMissing = "notification channel not found"
)

type Notifications struct{ *core }

func (s *Notifications) Create(ctx context.Context, actor Actor, in NotificationInput) (*storage.NotificationChannel, error) {
	channel, err := in.apply(nil, false)
	if err != nil {
		return nil, inputError(err)
	}
	if err := s.Store.CreateNotificationChannel(ctx, channel); err != nil {
		return nil, StoreError(err, notificationMissing, "failed to create notification channel")
	}
	s.audit.record(ctx, actor, "create", notificationEntity, channel.ID, "")
	return channel, nil
}

func (s *Notifications) Update(ctx context.Context, actor Actor, id int64, in NotificationInput) (*storage.NotificationChannel, error) {
	channel, err := s.Store.UpdateNotificationChannelWith(ctx, id, func(current *storage.NotificationChannel) (*storage.NotificationChannel, error) {
		next, err := in.apply(current, actor.SuperAdmin())
		return next, inputError(err)
	})
	if err != nil {
		return nil, StoreError(err, notificationMissing, "failed to update notification channel")
	}
	s.audit.record(ctx, actor, "update", notificationEntity, channel.ID, "")
	return channel, nil
}

func (s *Notifications) Delete(ctx context.Context, actor Actor, id int64) error {
	if err := s.Store.DeleteNotificationChannel(ctx, id, actor.MonitorAccess("monitors.read")...); err != nil {
		var needed *storage.ChannelNeededError
		if errors.As(err, &needed) {
			message := needed.Message(actor.Key.HasPermission("escalation_policies.read"), actor.Key.HasPermission("on_call.read"))
			return &Error{Kind: Conflict, Message: message, Err: err}
		}
		return StoreError(err, notificationMissing, "failed to delete notification channel")
	}
	s.audit.record(ctx, actor, "delete", notificationEntity, id, "")
	return nil
}

// Test delivers a sample incident through the channel right away.
func (s *Notifications) Test(ctx context.Context, id int64) error {
	channel, err := s.Store.GetNotificationChannel(ctx, id)
	if err != nil {
		return StoreError(err, notificationMissing, "failed to get notification channel")
	}
	if s.Notifier == nil {
		return unavailable("notification system not available")
	}
	sample := &storage.Incident{
		MonitorName: "Test Monitor",
		Status:      incident.StatusOpen,
		Cause:       "This is a test notification",
	}
	if err := s.Notifier.SendTest(ctx, channel, sample); err != nil {
		return &Error{Kind: Upstream, Message: "test notification failed: " + redact.DeliveryError(err.Error()), Err: err}
	}
	return nil
}

// FailedDeliveries counts the alerts given up on since the process started.
func (s *Notifications) FailedDeliveries() uint64 {
	var failed uint64
	if s.Notifier != nil {
		failed += s.Notifier.Stats().Failed
	}
	if s.SubscriberNotifier != nil {
		failed += s.SubscriberNotifier.Stats().Failed
	}
	return failed
}
