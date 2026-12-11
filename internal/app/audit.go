package app

import (
	"context"
	"log/slog"

	"github.com/y0f/asura/v4/internal/storage"
)

// Auditor writes the audit trail of completed operations.
type Auditor struct {
	store  storage.Store
	logger *slog.Logger
}

func (a *Auditor) Record(ctx context.Context, entry storage.AuditEntry) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), followUpTimeout)
	defer cancel()
	if err := a.store.InsertAudit(ctx, &entry); err != nil {
		a.logger.Error("audit log failed", "action", entry.Action, "entity", entry.Entity, "error", err)
	}
}

func (a *Auditor) record(ctx context.Context, actor Actor, action, entity string, id int64, detail string) {
	a.Record(ctx, storage.AuditEntry{Action: action, Entity: entity, EntityID: id, APIKeyName: actor.Name(), Detail: detail})
}
