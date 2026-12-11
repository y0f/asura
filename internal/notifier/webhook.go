package notifier

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/y0f/asura/v4/internal/storage"
)

// WebhookSettings holds webhook-specific configuration.
type WebhookSettings struct {
	URL    string `json:"url"`
	Secret string `json:"secret,omitempty"` // HMAC-SHA256 signing secret
}

type WebhookSender struct {
	AllowPrivate bool
}

func (s *WebhookSender) Type() string { return "webhook" }

func (s *WebhookSender) Send(ctx context.Context, channel *storage.NotificationChannel, payload *Payload) error {
	var settings WebhookSettings
	if err := json.Unmarshal(channel.Settings, &settings); err != nil {
		return permanent(fmt.Errorf("invalid webhook settings: %w", err))
	}
	if settings.URL == "" {
		return permanent(fmt.Errorf("webhook URL is required"))
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return permanent(fmt.Errorf("encode payload: %w", err))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, settings.URL, bytes.NewReader(body))
	if err != nil {
		return permanent(fmt.Errorf("create request: %w", err))
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Asura")

	if payload.DeliveryID != "" {
		req.Header.Set("X-Asura-Delivery", payload.DeliveryID)
	}

	if settings.Secret != "" {
		mac := hmac.New(sha256.New, []byte(settings.Secret))
		mac.Write(body)
		sig := hex.EncodeToString(mac.Sum(nil))
		req.Header.Set("X-Asura-Signature", "sha256="+sig)
	}

	return post(newHTTPClient(s.AllowPrivate), req, "webhook")
}
