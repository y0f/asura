package web

import (
	"net/http"
	"slices"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

func (h *Handler) OnCallRotations(w http.ResponseWriter, r *http.Request) {
	h.renderRotations(w, r, views.OnCallListParams{})
}

// renderRotations lists the rotations. params may hold a rejected submission,
// shown again in its form with the reason.
func (h *Handler) renderRotations(w http.ResponseWriter, r *http.Request, params views.OnCallListParams) {
	rotations, err := h.store.ListOnCallRotations(r.Context())
	if err != nil {
		h.failRead(w, r, err, "failed to load on-call rotations")
		return
	}
	channels, err := h.readableChannels(r)
	if err != nil {
		h.failRead(w, r, err, "failed to load on-call channels")
		return
	}
	params.LayoutParams = h.newLayoutParams(w, r, "On-call", "on-call")
	params.Rotations, params.Channels = rotations, channels
	h.renderComponent(w, r, views.OnCallListPage(params))
}

func (h *Handler) OnCallCreate(w http.ResponseWriter, r *http.Request) {
	if !h.parseForm(w, r) {
		return
	}
	rotation, err := rotationForm(r)
	if err == nil {
		err = h.app.OnCall.Create(r.Context(), actor(r), rotation)
	}
	if err != nil {
		h.rejectRotation(w, r, rotation, err)
		return
	}
	h.done(w, r, "Rotation created", "/on-call")
}

func (h *Handler) OnCallUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	if !h.parseForm(w, r) {
		return
	}
	submitted, err := rotationForm(r)
	if err == nil {
		_, err = h.app.OnCall.Update(r.Context(), actor(r), id, func(rotation *storage.OnCallRotation) error {
			rotation.Name, rotation.Period = submitted.Name, submitted.Period
			if r.Form.Has("channels_present") {
				reassign(rotation, submitted.ChannelIDs)
			}
			return nil
		})
	}
	if err != nil {
		submitted.ID = id
		h.rejectRotation(w, r, submitted, err)
		return
	}
	h.done(w, r, "Rotation updated", "/on-call")
}

// reassign changes the channels and keeps the turn of the current one, if it
// stays in the rotation.
func reassign(rotation *storage.OnCallRotation, channelIDs []int64) {
	var current int64
	if rotation.CurrentIndex < len(rotation.ChannelIDs) {
		current = rotation.ChannelIDs[rotation.CurrentIndex]
	}
	rotation.ChannelIDs = channelIDs
	rotation.CurrentIndex = max(0, slices.Index(channelIDs, current))
}

func rotationForm(r *http.Request) (*storage.OnCallRotation, error) {
	rotation := &storage.OnCallRotation{Name: r.FormValue("name"), Period: r.FormValue("period")}
	var err error
	if rotation.ChannelIDs, err = positiveIDs(r.Form["channel_ids[]"]); err != nil {
		return rotation, app.InvalidInput("select valid notification channels")
	}
	return rotation, nil
}

// rejectRotation shows an invalid submission again, so that it can be
// corrected.
func (h *Handler) rejectRotation(w http.ResponseWriter, r *http.Request, rotation *storage.OnCallRotation, err error) {
	if !h.correctable(r, "/on-call", err) {
		h.failOn(w, r, "/on-call", err)
		return
	}
	h.renderRotations(w, r, views.OnCallListParams{Draft: rotation, Rejection: rejection(err)})
}

func (h *Handler) OnCallDelete(w http.ResponseWriter, r *http.Request) {
	h.remove(w, r, h.app.OnCall.Delete, "Rotation deleted", "/on-call")
}

func (h *Handler) OnCallOverride(w http.ResponseWriter, r *http.Request) {
	if !h.parseForm(w, r) {
		return
	}
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	channelID, until, err := overrideForm(r)
	if err == nil {
		_, err = h.app.OnCall.Override(r.Context(), actor(r), id, channelID, until)
	}
	if err != nil {
		h.rejectOverride(w, r, id, err)
		return
	}
	message := "Override cleared"
	if channelID != nil {
		message = "Override set"
	}
	h.done(w, r, message, "/on-call")
}

// rejectOverride shows an invalid override again, so that it can be corrected.
func (h *Handler) rejectOverride(w http.ResponseWriter, r *http.Request, id int64, err error) {
	if !h.correctable(r, "/on-call", err) {
		h.failOn(w, r, "/on-call", err)
		return
	}
	draft := &views.OverrideDraft{RotationID: id, ChannelID: r.FormValue("override_channel_id"), Until: r.FormValue("override_until")}
	h.renderRotations(w, r, views.OnCallListParams{Override: draft, Rejection: views.Rejection{
		Field: "override_until", Message: rejection(err).Message,
	}})
}

// overrideForm returns nil values when no channel is selected, which clears
// the override.
func overrideForm(r *http.Request) (*int64, *time.Time, error) {
	if r.FormValue("override_channel_id") == "" {
		return nil, nil, nil
	}
	channelID := optionalID(r.FormValue("override_channel_id"))
	until, err := formTime(r, "override_until")
	if channelID == nil || err != nil || !until.After(time.Now()) {
		return nil, nil, app.InvalidInput("choose when the override ends, in the future")
	}
	return channelID, &until, nil
}
