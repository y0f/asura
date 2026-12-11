package web

import (
	"context"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestAverageLatencyLeavesOutTheEventStream(t *testing.T) {
	_, store := storeHandler(t)
	ctx, now := context.Background(), time.Now().UTC()
	logs := []*storage.RequestLog{
		{Method: "GET", Path: "/monitors", StatusCode: 200, LatencyMs: 10, CreatedAt: now},
		{Method: "GET", Path: "/asura/events", StatusCode: 200, LatencyMs: 90000, CreatedAt: now},
	}
	if err := store.InsertRequestLogBatch(ctx, logs); err != nil {
		t.Fatal(err)
	}
	stats, err := store.GetRequestLogStats(ctx, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil || stats.TotalRequests != 2 || stats.AvgLatencyMs != 10 {
		t.Errorf("stats %+v, %v; want 2 requests of 10 ms", stats, err)
	}
}
