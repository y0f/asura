package httputil

import (
	"context"

	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
)

// NotificationHistoryResponse keeps delivery status separate from permission to
// read its related resources, and replaces provider errors, which can contain
// credentials, by a safe reason.
func NotificationHistoryResponse(ctx context.Context, result *storage.PaginatedResult) (*storage.PaginatedResult, error) {
	key := GetAPIKey(ctx)
	return ProjectPage(result, func(row *storage.NotificationHistory) *storage.NotificationHistory {
		entry := *row
		if !key.HasPermission("notifications.read") {
			entry.ChannelName, entry.ChannelType = "", ""
		}
		if entry.MonitorID == nil || !key.AllowsMonitor("monitors.read", *entry.MonitorID, entry.MonitorGroupID) {
			entry.MonitorName = ""
		}
		entry.Error = redact.DeliveryError(entry.Error)
		return &entry
	})
}
