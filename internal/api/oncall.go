package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

func (h *Handler) ListOnCallRotations(w http.ResponseWriter, r *http.Request) {
	rotations, err := h.store.ListOnCallRotations(r.Context())
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list rotations"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, listing(rotations))
}

func (h *Handler) CreateOnCallRotation(w http.ResponseWriter, r *http.Request) {
	var rotation storage.OnCallRotation
	if !h.decode(w, r, &rotation) {
		return
	}
	if err := h.app.OnCall.Create(r.Context(), actor(r), &rotation); err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusCreated, actor(r).Can("on_call.read"), rotation.ID, rotation)
}

func (h *Handler) UpdateOnCallRotation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body json.RawMessage
	if !h.decode(w, r, &body) {
		return
	}
	rotation, err := h.app.OnCall.Update(r.Context(), actor(r), id, func(current *storage.OnCallRotation) error {
		return decodeObject(body, current)
	})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusOK, actor(r).Can("on_call.read"), rotation.ID, rotation)
}

// decodeObject merges a JSON object into v, keeping the fields it omits.
func decodeObject(body json.RawMessage, v any) error {
	body = bytes.TrimSpace(body)
	if len(body) == 0 || body[0] != '{' {
		return errors.New("a JSON object is required")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func (h *Handler) DeleteOnCallRotation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.app.OnCall.Delete(r.Context(), actor(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	writeStatus(w, "deleted")
}

func (h *Handler) OnCallOverride(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var input struct {
		ChannelID *int64     `json:"override_channel_id"`
		Until     *time.Time `json:"override_until"`
	}
	if !h.decode(w, r, &input) {
		return
	}
	rotation, err := h.app.OnCall.Override(r.Context(), actor(r), id, input.ChannelID, input.Until)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusOK, actor(r).Can("on_call.read"), rotation.ID, rotation)
}

type onCallEntry struct {
	RotationID   int64  `json:"rotation_id"`
	RotationName string `json:"rotation_name"`
	ChannelID    int64  `json:"channel_id"`
	ChannelName  string `json:"channel_name,omitempty"`
	Override     bool   `json:"override"`
}

func (h *Handler) GetCurrentOnCall(w http.ResponseWriter, r *http.Request) {
	rotations, err := h.store.ListOnCallRotations(r.Context())
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list rotations"))
		return
	}
	channelNames, err := h.readableChannelNames(r)
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list channels"))
		return
	}
	current := []onCallEntry{}
	for _, rotation := range rotations {
		channelID := rotation.CurrentOnCallChannelID()
		if channelID == 0 {
			continue
		}
		current = append(current, onCallEntry{
			RotationID:   rotation.ID,
			RotationName: rotation.Name,
			ChannelID:    channelID,
			ChannelName:  channelNames[channelID],
			Override:     rotation.OverrideActive(time.Now()),
		})
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{"on_call": current})
}

// readableChannelNames is empty when the caller may not read channels.
func (h *Handler) readableChannelNames(r *http.Request) (map[int64]string, error) {
	names := make(map[int64]string)
	if !actor(r).Can("notifications.read") {
		return names, nil
	}
	channels, err := h.store.ListNotificationChannels(r.Context())
	if err != nil {
		return nil, err
	}
	for _, channel := range channels {
		names[channel.ID] = channel.Name
	}
	return names, nil
}
