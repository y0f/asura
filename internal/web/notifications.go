package web

import (
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

func (h *Handler) Notifications(w http.ResponseWriter, r *http.Request) {
	h.renderNotifications(w, r, nil, views.Rejection{})
}

// renderNotifications lists the channels. A draft is a rejected submission,
// shown again in the form with the reason.
func (h *Handler) renderNotifications(w http.ResponseWriter, r *http.Request, draft *views.ChannelDraft, rejected views.Rejection) {
	channels, err := h.store.ListNotificationChannels(r.Context())
	if err != nil {
		h.failRead(w, r, err, "failed to load notification channels")
		return
	}
	params := views.NotificationListParams{
		LayoutParams: h.newLayoutParams(w, r, "Notifications", "notifications"),
		Channels:     channels,
		Rejection:    rejected,
	}
	if draft != nil {
		params.DraftJSON = views.ChannelDraftJSON(draft, channels)
	}
	h.renderComponent(w, r, views.NotificationListPage(params))
}

// readableChannels returns no channels when the key may not read them.
func (h *Handler) readableChannels(r *http.Request) ([]*storage.NotificationChannel, error) {
	if !actor(r).Can("notifications.read") {
		return nil, nil
	}
	return h.store.ListNotificationChannels(r.Context())
}

func (h *Handler) NotificationCreate(w http.ResponseWriter, r *http.Request) {
	channel, input, err := h.notificationForm(r)
	if err == nil {
		_, err = h.app.Notifications.Create(r.Context(), actor(r), input)
	}
	if err != nil {
		h.rejectNotification(w, r, channel, err)
		return
	}
	h.done(w, r, "Notification channel created", "/notifications")
}

func (h *Handler) NotificationUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	channel, input, err := h.notificationForm(r)
	if err == nil {
		_, err = h.app.Notifications.Update(r.Context(), actor(r), id, input)
	}
	if err != nil {
		if channel != nil {
			channel.ID = id
		}
		h.rejectNotification(w, r, channel, err)
		return
	}
	h.done(w, r, "Notification channel updated", "/notifications")
}

// notificationForm returns the submitted channel, when readable, also if its
// input is rejected.
func (h *Handler) notificationForm(r *http.Request) (*storage.NotificationChannel, app.NotificationInput, error) {
	channel, err := h.parseNotificationForm(r)
	if err != nil {
		return channel, app.NotificationInput{}, app.InvalidInput(err.Error())
	}
	input, err := notificationInput(r, channel)
	return channel, input, err
}

// rejectNotification shows an invalid submission again, so that it can be
// corrected.
func (h *Handler) rejectNotification(w http.ResponseWriter, r *http.Request, channel *storage.NotificationChannel, err error) {
	if channel == nil || !h.correctable(r, "/notifications", err) {
		h.failOn(w, r, "/notifications", err)
		return
	}
	draft, blanked := channelDraft(r, channel)
	h.renderNotifications(w, r, draft, channelRejection(r, channel.Type, err).Reenter(credentialNames(blanked)))
}

func (h *Handler) NotificationDelete(w http.ResponseWriter, r *http.Request) {
	h.remove(w, r, h.app.Notifications.Delete, "Notification channel deleted", "/notifications")
}

func (h *Handler) NotificationTest(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	err := h.app.Notifications.Test(r.Context(), id)
	switch {
	case err == nil:
		h.done(w, r, "Test notification sent", "/notifications")
	case app.AsError(err).Kind == app.Upstream:
		h.failOn(w, r, "/notifications", err)
	default:
		h.fail(w, r, err)
	}
}

func (h *Handler) NotificationHistory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := storage.NotifHistoryFilter{
		Access:    actor(r).MonitorAccess("notification_history.read"),
		Status:    q.Get("status"),
		EventType: q.Get("event_type"),
	}
	if id := optionalID(q.Get("channel_id")); id != nil {
		f.ChannelID = *id
	}
	result, err := lastPage(httputil.ParsePagination(r, 20), func(page storage.Pagination) (*storage.PaginatedResult, error) {
		return h.store.ListNotificationHistory(r.Context(), f, page)
	})
	if err == nil {
		result, err = httputil.NotificationHistoryResponse(r.Context(), result)
	}
	if err != nil {
		h.failRead(w, r, err, "failed to load notification history")
		return
	}
	channels, err := h.readableChannels(r)
	if err != nil {
		h.failRead(w, r, err, "failed to load notification history")
		return
	}
	h.renderComponent(w, r, views.NotificationHistoryPage(views.NotificationHistoryParams{
		LayoutParams: h.newLayoutParams(w, r, "Notification history", "notification-history"),
		Result:       result,
		Channels:     channels,
		Filter:       f,
	}))
}
