package telemetry

import (
	"context"
	"testing"
)

// spec: telemetry/pending-records-are-bounded-and-retried-in-order
func TestQueueEvictionBySize(t *testing.T) {
	dir := t.TempDir()
	q := NewQueue(dir)
	q.maxBytes = 100

	payloads := [][]byte{
		[]byte("012345678901234567890123456789012345678901234567890123456789"),
		[]byte("abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz"),
		[]byte("ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"),
	}

	for i, p := range payloads {
		if err := q.Push(context.Background(), Route{Name: "primary", Signal: queueSubdirMetrics}, p); err != nil {
			t.Fatalf("push %d: %v", i, err)
		}
	}

	if q.Size() > q.maxBytes {
		t.Fatalf("queue size %d exceeds max %d", q.Size(), q.maxBytes)
	}

	// Only the most recent payload should fit after eviction.
	if q.Count() != 1 {
		t.Fatalf("count = %d, want 1 after size eviction", q.Count())
	}
}
