package notifier

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/y0f/asura/v4/internal/storage"
)

type GotifySettings struct {
	ServerURL string `json:"server_url"`
	AppToken  string `json:"app_token"`
	Priority  int    `json:"priority"`
}

type GotifySender struct {
	AllowPrivate bool
}

func (s *GotifySender) Type() string { return "gotify" }

func (s *GotifySender) Send(ctx context.Context, channel *storage.NotificationChannel, payload *Payload) error {
	// Keep Asura's default for omitted settings; zero is a valid explicit priority.
	settings := GotifySettings{Priority: 5}
	if err := json.Unmarshal(channel.Settings, &settings); err != nil {
		return permanent(fmt.Errorf("invalid gotify settings: %w", err))
	}
	if settings.ServerURL == "" {
		return permanent(fmt.Errorf("gotify server_url is required"))
	}
	if settings.AppToken == "" {
		return permanent(fmt.Errorf("gotify app_token is required"))
	}

	text := FormatMessage(payload)
	title := "Asura Alert"
	if payload.Monitor != nil {
		title = payload.Monitor.Name
	}

	endpoint := strings.TrimRight(settings.ServerURL, "/") + "/message"
	return postJSON(ctx, "gotify", endpoint, s.AllowPrivate, map[string]any{
		"title":    title,
		"message":  text,
		"priority": settings.Priority,
	}, "X-Gotify-Key", settings.AppToken)
}
