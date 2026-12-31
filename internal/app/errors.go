package app

import (
	"database/sql"
	"errors"

	"github.com/y0f/asura/v4/internal/storage"
)

// Kind classifies a failed operation independently of any transport.
type Kind int

const (
	Internal Kind = iota
	Invalid
	Unprocessable
	TooLarge
	Forbidden
	NotFound
	Conflict
	Unavailable
	Upstream
)

// Error is returned by every service. Message is safe to show to the caller;
// Err, when set, is the underlying cause and belongs in the log only.
type Error struct {
	Kind    Kind
	Message string
	Err     error
}

func (e *Error) Error() string { return e.Message }
func (e *Error) Unwrap() error { return e.Err }

// AsError returns the service error in err. Any other error becomes Internal,
// so an unclassified failure can never be shown to a caller.
func AsError(err error) *Error {
	var appErr *Error
	if errors.As(err, &appErr) {
		return appErr
	}
	return &Error{Kind: Internal, Message: "internal server error", Err: err}
}

// InvalidInput is the error for a request that is malformed before any service
// sees it.
func InvalidInput(message string) error { return &Error{Kind: Invalid, Message: message} }

func forbidden(message string) error   { return &Error{Kind: Forbidden, Message: message} }
func notFound(message string) error    { return &Error{Kind: NotFound, Message: message} }
func unavailable(message string) error { return &Error{Kind: Unavailable, Message: message} }

// sentinels maps domain errors to their kind. The caller sees only the
// sentinel's own text, because the error wrapping it may carry database
// details, unless detailed says the whole chain is written for callers.
var sentinels = []struct {
	err      error
	kind     Kind
	detailed bool
}{
	{storage.ErrGroupNotEmpty, Conflict, false},
	{storage.ErrGroupNameConflict, Conflict, false},
	{storage.ErrTagNameConflict, Conflict, false},
	{storage.ErrIncidentConflict, Conflict, false},
	{storage.ErrStatusPageSlugConflict, Conflict, false},
	{storage.ErrProxyInUse, Conflict, false},
	{storage.ErrChannelNeeded, Conflict, false},

	{storage.ErrProxyRoutingForbidden, Forbidden, false},
	{storage.ErrStatusPageMonitorAccess, Forbidden, false},
	{storage.ErrStatusPageIncidentAccess, Forbidden, false},
	{ErrMonitorRelationForbidden, Forbidden, true},
	{ErrEscalationChannelPermission, Forbidden, false},
	{ErrStatusPageAnalytics, Forbidden, false},

	{storage.ErrInvalidMonitorProxy, Invalid, false},
	{storage.ErrInvalidMonitorRelation, Invalid, false},
	{storage.ErrInvalidEscalationChannels, Invalid, false},
	{storage.ErrInvalidStatusPageMonitors, Invalid, false},
	{storage.ErrProxyPasswordStorage, Invalid, false},
	{storage.ErrInvalidRotation, Invalid, true},
	{storage.ErrInvalidConfiguration, Invalid, true},

	{storage.ErrSubscriberLimit, Unavailable, false},
}

func classified(err error) (*Error, bool) {
	var appErr *Error
	if errors.As(err, &appErr) {
		return appErr, true
	}
	for _, s := range sentinels {
		if !errors.Is(err, s.err) {
			continue
		}
		message := s.err.Error()
		if s.detailed {
			message = err.Error()
		}
		return &Error{Kind: s.kind, Message: message, Err: err}, true
	}
	return nil, false
}

// inputError classifies a rejected input: forbidden or conflicting when it
// names such a sentinel, otherwise invalid with the validator's message.
func inputError(err error) error {
	if err == nil {
		return nil
	}
	if appErr, ok := classified(err); ok {
		return appErr
	}
	return &Error{Kind: Invalid, Message: err.Error(), Err: err}
}

// StoreError classifies a failed store read or write. missing is the message
// for a row that does not exist or is out of the actor's scope; failure
// describes an unexpected error.
func StoreError(err error, missing, failure string) error {
	if err == nil {
		return nil
	}
	if appErr, ok := classified(err); ok {
		return appErr
	}
	if errors.Is(err, sql.ErrNoRows) {
		return &Error{Kind: NotFound, Message: missing, Err: err}
	}
	return &Error{Kind: Internal, Message: failure, Err: err}
}
