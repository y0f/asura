package storage

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The caller's context covers the wait for the writer, not the write.
func TestWriteTransactionOutlivesItsCaller(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := s.CreateTag(ctx, &Tag{Name: "waiting", Color: "#111111"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waited for the writer beyond the deadline: %v", err)
	}
	if err := s.EnqueueNotification(ctx, OutboxEvent{Key: "k", Type: "test"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("began a transaction beyond the deadline: %v", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO meta (key, value) VALUES ('interrupted', '1')"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var value string
	if err := s.readDB.QueryRowContext(t.Context(), "SELECT value FROM meta WHERE key='interrupted'").Scan(&value); err != nil || value != "1" {
		t.Fatalf("committed write: %q %v", value, err)
	}
	if err := s.CreateTag(t.Context(), &Tag{Name: "after", Color: "#111111"}); err != nil {
		t.Fatalf("writer was not returned: %v", err)
	}
}
