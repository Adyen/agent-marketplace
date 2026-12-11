package store_test

import (
	"context"
	"errors"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"strings"
	"testing"
)

// spec: marketplace-publication/failed-publication-records-the-conflict-cause
// spec: marketplace-publication/acquisition-failure-records-a-sanitized-cause
func TestFailedRefreshAttemptRecordsCodeAndSanitizedCause(t *testing.T) {
	ctx := context.Background()
	meta, managed := managedStore(t)
	if _, err := managed.ApplyManagedConfiguration(ctx, managedRuntimeRequest(0, "adopt")); err != nil {
		t.Fatal(err)
	}
	recorder := meta.(store.ManagedRefreshAttemptStore)
	_, fence := enqueueRuntimeRefresh(t, meta, "failed-refresh", 1, 1, 1, "", 1)
	if err := recorder.RecordManagedRefreshAttempt(ctx, fence, "started", ""); err != nil {
		t.Fatal(err)
	}
	failure := store.ManagedRefreshFailure{Code: "acquisition/scheduled", Cause: "registry acquisition failed"}
	if err := recorder.RecordManagedRefreshAttempt(ctx, fence, "failed", "", failure); err != nil {
		t.Fatalf("failed attempt rejected: %v", err)
	}
	events, err := recorder.ListManagedRefreshAttempts(ctx, store.ManagedRefreshAttemptQuery{Marketplace: "managed-test", JobID: fence.JobID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var started, failed *store.ManagedRefreshAttempt
	for i := range events {
		switch events[i].Outcome {
		case "started":
			started = &events[i]
		case "failed":
			failed = &events[i]
		}
	}
	if started == nil || failed == nil {
		t.Fatalf("expected started and failed attempts: %+v", events)
	}
	if started.FailureCode != "" || started.FailureCause != "" {
		t.Fatalf("started attempt carried failure fields: %+v", started)
	}
	if failed.FailureCode != "acquisition/scheduled" || failed.FailureCause != "registry acquisition failed" {
		t.Fatalf("failed attempt missing code/cause: %+v", failed)
	}
	if strings.Contains(failed.FailureCause, "credential=never-expose-this") {
		t.Fatalf("failure cause leaked raw job payload: %+v", failed)
	}

	if err := recorder.RecordManagedRefreshAttempt(ctx, fence, "started", "", failure); !errors.Is(err, store.ErrManagedAttemptInvalid) {
		t.Fatalf("started with failure fields: %v", err)
	}
}
