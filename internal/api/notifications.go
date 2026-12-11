package api

import (
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
)

func (h *Handler) ListNotifications(w http.ResponseWriter, r *http.Request) {
	channels, err := h.store.ListNotificationChannels(r.Context())
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list notification channels"))
		return
	}
	for i, channel := range channels {
		channels[i] = notificationResponse(channel)
	}
	httputil.WriteJSON(w, http.StatusOK, listing(channels))
}

func (h *Handler) CreateNotification(w http.ResponseWriter, r *http.Request) {
	var input app.NotificationInput
	if !h.decode(w, r, &input) {
		return
	}
	channel, err := h.app.Notifications.Create(r.Context(), actor(r), input)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeNotification(w, r, http.StatusCreated, channel)
}

func (h *Handler) UpdateNotification(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var input app.NotificationInput
	if !h.decode(w, r, &input) {
		return
	}
	channel, err := h.app.Notifications.Update(r.Context(), actor(r), id, input)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeNotification(w, r, http.StatusOK, channel)
}

func writeNotification(w http.ResponseWriter, r *http.Request, status int, channel *storage.NotificationChannel) {
	writeSaved(w, status, actor(r).Can("notifications.read"), channel.ID, notificationResponse(channel))
}

func notificationResponse(channel *storage.NotificationChannel) *storage.NotificationChannel {
	response := redact.Notification(channel)
	response.Events = nonNil(response.Events)
	return response
}

func (h *Handler) DeleteNotification(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.app.Notifications.Delete(r.Context(), actor(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	writeStatus(w, "deleted")
}

func (h *Handler) TestNotification(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.app.Notifications.Test(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	writeStatus(w, "sent")
}

func (h *Handler) ListNotificationHistory(w http.ResponseWriter, r *http.Request) {
	q := httputil.NewQuery(r)
	filter := storage.NotifHistoryFilter{
		Access:    actor(r).MonitorAccess("notification_history.read"),
		Status:    q.OneOf("status", "sent", "failed"),
		EventType: q.String("event_type"),
	}
	if id := q.ID("channel_id"); id != nil {
		filter.ChannelID = *id
	}
	page := q.Pagination()
	if err := q.Err(); err != nil {
		httputil.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := h.store.ListNotificationHistory(r.Context(), filter, page)
	if err == nil {
		result, err = httputil.NotificationHistoryResponse(r.Context(), result)
	}
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list notification history"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, result)
}
