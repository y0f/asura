package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/y0f/asura/v4/internal/storage"
)

const subscriberEntity = "subscriber"

// ErrNoSubscriberEmail refuses an email subscription without a mail server.
var ErrNoSubscriberEmail = &Error{Kind: Unavailable, Message: "this status page does not send email; use a webhook instead"}

type Subscribers struct{ *core }

// SendsEmail reports whether visitors can subscribe with an email address.
func (s *Subscribers) SendsEmail() bool {
	return s.SubscriberNotifier != nil && s.SubscriberNotifier.MailConfigured()
}

// Subscribe adds a public subscriber to page and returns the page as it was at
// that moment. A destination that is already subscribed reports success, so
// the response does not disclose who subscribed.
func (s *Subscribers) Subscribe(ctx context.Context, page *storage.StatusPage, audience storage.PublicStatusPageAudience, in SubscriptionInput) (*storage.StatusPage, error) {
	if in.Type == "email" && !s.SendsEmail() {
		return page, ErrNoSubscriberEmail
	}
	if msg := in.validate(ctx, s.Config.Monitor.AllowPrivateTargets); msg != "" {
		return page, InvalidInput(msg)
	}
	subscriber := &storage.StatusPageSubscriber{
		StatusPageID: page.ID,
		Type:         in.Type,
		Email:        in.Email,
		WebhookURL:   in.WebhookURL,
		Confirmed:    in.Type == "webhook",
	}
	current, err := s.Store.CreatePublicStatusPageSubscriber(ctx, subscriber, storage.PublicStatusPageAccess{
		ExpectedPasswordHash: page.PasswordHash, Audience: audience,
	})
	switch {
	case errors.Is(err, storage.ErrSubscriberExists):
		return current, nil
	case errors.Is(err, storage.ErrSubscriberLimit):
		return page, &Error{Kind: Unavailable, Message: "this status page is not accepting new subscribers", Err: err}
	case err != nil:
		return page, StoreError(err, statusPageMissing, "failed to create subscription")
	}
	if in.Type == "email" {
		return current, s.sendConfirmation(ctx, subscriber, current)
	}
	return current, nil
}

// sendConfirmation removes the new subscriber when its email cannot be queued,
// so an unconfirmable subscription does not block a retry.
func (s *Subscribers) sendConfirmation(ctx context.Context, subscriber *storage.StatusPageSubscriber, page *storage.StatusPage) error {
	err := s.SubscriberNotifier.QueueConfirmationEmail(ctx, subscriber)
	if err == nil {
		return nil
	}
	s.Logger.Error("queue confirmation email", "subscriber_id", subscriber.ID, "error", err)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), followUpTimeout)
	defer cancel()
	if cleanupErr := s.Store.DeleteSubscriber(ctx, page.ID, subscriber.ID); cleanupErr != nil {
		s.Logger.Error("remove rejected subscription", "subscriber_id", subscriber.ID, "error", cleanupErr)
	}
	return &Error{Kind: Unavailable, Message: "confirmation email unavailable; try again later", Err: err}
}

const invalidLink = "this link is invalid or already used"

// CheckLink reports whether an emailed link still belongs to a subscription.
func (s *Subscribers) CheckLink(ctx context.Context, pageID int64, token string) error {
	subscriber, err := s.Store.GetSubscriberByToken(ctx, token)
	if err == nil && subscriber.StatusPageID != pageID {
		err = sql.ErrNoRows
	}
	return StoreError(err, invalidLink, "failed to check subscription link")
}

// Confirm activates the subscription behind an emailed link.
func (s *Subscribers) Confirm(ctx context.Context, pageID int64, token string) error {
	if token == "" {
		return notFound(invalidLink)
	}
	return StoreError(s.Store.ConfirmPageSubscriber(ctx, pageID, token), invalidLink, "failed to confirm subscription")
}

// Unsubscribe removes the subscription behind an emailed link. A subscription
// that no longer exists is the outcome the subscriber wants.
func (s *Subscribers) Unsubscribe(ctx context.Context, pageID int64, token string) error {
	if token == "" {
		return nil
	}
	err := s.Store.DeletePageSubscriberByToken(ctx, pageID, token)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return StoreError(err, "", "failed to unsubscribe")
}

// Delete removes a subscriber of the given page only.
func (s *Subscribers) Delete(ctx context.Context, actor Actor, pageID, id int64) error {
	if err := s.Store.DeleteSubscriber(ctx, pageID, id); err != nil {
		return StoreError(err, "subscriber not found", "failed to delete subscriber")
	}
	s.audit.record(ctx, actor, "delete", subscriberEntity, id, fmt.Sprintf("deleted subscriber %d", id))
	return nil
}
