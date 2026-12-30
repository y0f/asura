package notifier

import (
	"context"
	"encoding/json"
	"fmt"
	"html"

	"github.com/y0f/asura/v4/internal/storage"
)

type TelegramSettings struct {
	BotToken string `json:"bot_token"`
	ChatID   string `json:"chat_id"`
}

type TelegramSender struct{}

func (s *TelegramSender) Type() string { return "telegram" }

func (s *TelegramSender) Send(ctx context.Context, channel *storage.NotificationChannel, payload *Payload) error {
	var settings TelegramSettings
	if err := json.Unmarshal(channel.Settings, &settings); err != nil {
		return permanent(fmt.Errorf("invalid telegram settings: %w", err))
	}

	if settings.BotToken == "" || settings.ChatID == "" {
		return permanent(fmt.Errorf("telegram bot_token and chat_id are required"))
	}

	text := html.EscapeString(linkedMessage(payload))
	url := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", settings.BotToken)

	return postJSON(ctx, "telegram", url, false, map[string]any{
		"chat_id":    settings.ChatID,
		"text":       text,
		"parse_mode": "HTML",
		// The preview of a link to Asura would only show its login page.
		"link_preview_options": map[string]bool{"is_disabled": true},
	})
}
