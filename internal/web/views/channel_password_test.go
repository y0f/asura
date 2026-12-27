package views

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestChannelDialogOffersToRemoveAURLPassword(t *testing.T) {
	for address, want := range map[string]bool{"https://user:private@push.test": true, "https://push.test": false} {
		ch := &storage.NotificationChannel{ID: 1, Type: "ntfy", Settings: json.RawMessage(`{"server_url":"` + address + `","topic":"t"}`)}
		text := ChannelEditJSON(ch)
		if strings.Contains(text, "private") || strings.Contains(text, `"secrets_set":["server_url"]`) != want {
			t.Errorf("%s: %s", address, text)
		}
	}
}
