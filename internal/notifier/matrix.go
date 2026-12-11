package notifier

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/y0f/asura/v4/internal/storage"
)

type MatrixSettings struct {
	Homeserver  string `json:"homeserver"`
	AccessToken string `json:"access_token"`
	RoomID      string `json:"room_id"`
}

type MatrixSender struct {
	AllowPrivate bool
}

func (s *MatrixSender) Type() string { return "matrix" }

func (s *MatrixSender) Send(ctx context.Context, channel *storage.NotificationChannel, payload *Payload) error {
	var settings MatrixSettings
	if err := json.Unmarshal(channel.Settings, &settings); err != nil {
		return permanent(fmt.Errorf("invalid matrix settings: %w", err))
	}
	if settings.Homeserver == "" {
		return permanent(fmt.Errorf("matrix homeserver is required"))
	}
	if settings.AccessToken == "" {
		return permanent(fmt.Errorf("matrix access_token is required"))
	}
	if settings.RoomID == "" {
		return permanent(fmt.Errorf("matrix room_id is required"))
	}

	homeserver := strings.TrimRight(settings.Homeserver, "/")
	txnID := payload.DeliveryID
	if txnID == "" {
		txnID = rand.Text()
	}
	roomIDEncoded := url.PathEscape(settings.RoomID)
	endpoint := fmt.Sprintf("%s/_matrix/client/r0/rooms/%s/send/m.room.message/%s", homeserver, roomIDEncoded, txnID)

	text := FormatMessage(payload)
	body, _ := json.Marshal(map[string]string{
		"msgtype": "m.text",
		"body":    text,
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(body))
	if err != nil {
		return permanent(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+settings.AccessToken)

	return post(newHTTPClient(s.AllowPrivate), req, "matrix")
}
