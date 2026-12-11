package store_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"testing"
	"time"
)

func managedRuntimeRequest(parent int64, key string) store.ManagedChangeRequest {
	req := managedRequest(parent, key)
	req.Change.Snapshot = publicationSnapshot(1, 1, false, false, false)
	req.Jobs[0].Payload = []byte(fmt.Sprintf(`{"marketplace_id":"managed-test","registry_id":"registry","revision":%d}`, parent+1))
	return req
}

func enqueueRuntimeRefresh(t testing.TB, meta store.MetadataStore, id store.JobID, revision, generation, policy int64, parent store.JobID, maxAttempts int) (store.Job, store.ManagedFence) {
	t.Helper()
	ctx := context.Background()
	operation := "scheduled"
	if parent != "" {
		operation = "reconcile"
	}
	payload := []byte(fmt.Sprintf(`{"marketplace_id":"managed-test","registry_id":"registry","registry_generation":%d,"policy_revision":%d,"revision":%d,"parent_job_id":%q,"operation":%q,"raw_git_output":"credential=never-expose-this"}`, generation, policy, revision, parent, operation))
	if err := meta.EnqueueJob(ctx, store.Job{ID: id, Kind: "managed-refresh", Payload: payload, MaxAttempts: maxAttempts, IdempotencyKey: string(id)}); err != nil {
		t.Fatal(err)
	}
	job, err := meta.LeaseJobByID(ctx, id, "worker-"+string(id), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	fence := store.ManagedFence{Marketplace: "managed-test", RegistryGeneration: generation, PolicyRevision: policy, JobID: id, WorkerID: job.WorkerID, Attempt: job.Attempt}
	current, err := meta.(store.PublicationStore).CurrentRegistryPublication(ctx, "registry")
	if err == nil {
		fence.ExpectedPublicationID = current.ID
	} else if !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	return job, fence
}
