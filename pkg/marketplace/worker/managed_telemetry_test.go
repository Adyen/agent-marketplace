package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/acquire"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/admin"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/job"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// spec: marketplace-worker-telemetry/database-managed-refresh-records-outcome-duration-and-index-timestamp
// spec: marketplace-worker-telemetry/worker-metrics-contain-no-credentials-or-unbounded-values
func TestManagedRefreshRecordsWorkerTelemetry(t *testing.T) {
	ctx := context.Background()
	deps, _ := managedFixture(t)
	deps.Metrics = NewMetrics()
	repo, commit := newManagedTelemetryRepo(t)

	refresh := func(scope string, clone managedCloneFunc) error {
		t.Helper()
		if err := scheduleManaged(ctx, deps, scope); err != nil {
			return err
		}
		j, err := deps.MetadataStore.LeaseJob(ctx, "managed-refresh", "worker", time.Minute)
		if err != nil {
			return err
		}
		return processManagedRefresh(ctx, deps, j, "worker", clone)
	}
	if err := refresh("telemetry-success", fakeClone(repo, commit, nil)); err != nil {
		t.Fatalf("successful refresh: %v", err)
	}

	registry := "src-test"
	indexLabels := map[string]string{"registry": registry}
	index := workerMetric(t, deps.Metrics, "agent_marketplace_registry_last_successful_index_timestamp_seconds", indexLabels)
	if got := index.GetGauge().GetValue(); got == 0 {
		t.Fatal("successful managed refresh did not record its index timestamp")
	}
	indexedAt := index.GetGauge().GetValue()
	if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_consecutive_refresh_failures", indexLabels); got != 0 {
		t.Fatalf("consecutive refresh failures after success = %v, want 0", got)
	}

	secret := "credential-hunter2"
	for failure := 1; failure <= 2; failure++ {
		err := refresh(fmt.Sprintf("telemetry-failure-%d", failure), fakeClone(repo, commit, errors.New(secret)))
		if err == nil {
			t.Fatal("failed managed refresh returned nil")
		}
		if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_consecutive_refresh_failures", indexLabels); got != float64(failure) {
			t.Fatalf("consecutive refresh failures = %v after failure %d, want %d", got, failure, failure)
		}
		index = workerMetric(t, deps.Metrics, "agent_marketplace_registry_last_successful_index_timestamp_seconds", indexLabels)
		if got := index.GetGauge().GetValue(); got != indexedAt {
			t.Fatalf("failed managed refresh advanced last successful index from %v to %v", indexedAt, got)
		}
	}

	for _, trigger := range []struct {
		scope     string
		operation string
		label     string
	}{
		{scope: "telemetry-reconcile", operation: "reconcile", label: "config-change"},
		{scope: "telemetry-other", operation: "manual-reindex", label: "unknown"},
	} {
		view, err := managedView(ctx, deps)
		if err != nil {
			t.Fatal(err)
		}
		registry := view.Snapshot.Registries[0]
		jobID, err := enqueueManaged(ctx, deps, view, registry, "", view.Revision, trigger.scope, trigger.operation)
		if err != nil {
			t.Fatal(err)
		}
		j, err := deps.MetadataStore.LeaseJobByID(ctx, jobID, "worker", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		err = processManagedRefresh(ctx, deps, j, "worker", fakeClone(repo, commit, errors.New(secret)))
		if err == nil {
			t.Fatal("failed managed refresh returned nil")
		}
		if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_refreshes_total", map[string]string{"trigger": trigger.label, "outcome": "failed"}); got != 1 {
			t.Fatalf("failed refresh count for trigger %q = %v, want 1", trigger.label, got)
		}
	}

	if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_refreshes_total", map[string]string{"trigger": "reconciliation", "outcome": "succeeded"}); got != 1 {
		t.Fatalf("successful refresh count = %v, want 1", got)
	}
	if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_refreshes_total", map[string]string{"trigger": "reconciliation", "outcome": "failed"}); got != 2 {
		t.Fatalf("scheduled failed refresh count = %v, want 2", got)
	}
	if got := workerMetricSampleCount(t, deps.Metrics, "agent_marketplace_registry_refresh_duration_seconds", map[string]string{"outcome": "succeeded"}); got != 1 {
		t.Fatalf("successful refresh duration samples = %d, want 1", got)
	}
	if got := workerMetricSampleCount(t, deps.Metrics, "agent_marketplace_registry_refresh_duration_seconds", map[string]string{"outcome": "failed"}); got != 4 {
		t.Fatalf("failed refresh duration samples = %d, want 4", got)
	}
	assertWorkerMetricsHaveSafeLabels(t, deps.Metrics, secret)
}

// spec: marketplace-worker-telemetry/database-managed-refresh-records-outcome-duration-and-index-timestamp
func TestManagedRefreshRecordsMetricsForRegistryEnqueuedByAnotherWorker(t *testing.T) {
	ctx := context.Background()
	enqueuer, _ := managedFixture(t)
	enqueuer.Metrics = nil
	worker := enqueuer
	worker.Metrics = NewMetrics()
	repo, commit := newManagedTelemetryRepo(t)

	refresh := func(scope string, clone managedCloneFunc) error {
		t.Helper()
		if err := scheduleManaged(ctx, enqueuer, scope); err != nil {
			return err
		}
		j, err := enqueuer.MetadataStore.LeaseJob(ctx, "managed-refresh", "worker", time.Minute)
		if err != nil {
			return err
		}
		return processManagedRefresh(ctx, worker, j, "worker", clone)
	}

	labels := map[string]string{"registry": "src-test"}
	for failure := 1; failure <= 2; failure++ {
		err := refresh(fmt.Sprintf("other-worker-failure-%d", failure), fakeClone(repo, commit, errors.New("build failed")))
		if err == nil {
			t.Fatal("failed managed refresh returned nil")
		}
		if got := workerMetricValue(t, worker.Metrics, "agent_marketplace_registry_consecutive_refresh_failures", labels); got != float64(failure) {
			t.Fatalf("consecutive refresh failures = %v after failure %d, want %d", got, failure, failure)
		}
		if got := workerMetricValue(t, worker.Metrics, "agent_marketplace_registry_last_successful_index_timestamp_seconds", labels); got != 0 {
			t.Fatalf("failed managed refresh advanced last successful index to %v", got)
		}
	}

	if err := refresh("other-worker-success", fakeClone(repo, commit, nil)); err != nil {
		t.Fatalf("successful managed refresh: %v", err)
	}
	if got := workerMetricValue(t, worker.Metrics, "agent_marketplace_registry_consecutive_refresh_failures", labels); got != 0 {
		t.Fatalf("consecutive refresh failures after success = %v, want 0", got)
	}
	if got := workerMetricValue(t, worker.Metrics, "agent_marketplace_registry_last_successful_index_timestamp_seconds", labels); got == 0 {
		t.Fatal("successful managed refresh did not record its index timestamp")
	}
}

// spec: marketplace-worker-telemetry/removed-or-deactivated-managed-registry-drops-per-registry-series
func TestManagedDeactivatedRegistryDropsWorkerMetrics(t *testing.T) {
	const secret = "credential-hunter2"
	ctx := context.Background()
	deps, service := managedFixture(t)
	deps.Metrics = NewMetrics()
	repo, commit := newManagedTelemetryRepo(t)
	if err := scheduleManaged(ctx, deps, "cleanup"); err != nil {
		t.Fatal(err)
	}
	j, err := deps.MetadataStore.LeaseJob(ctx, "managed-refresh", "worker", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := processManagedRefresh(ctx, deps, j, "worker", fakeClone(repo, commit, errors.New(secret))); err == nil {
		t.Fatal("failed managed refresh returned nil")
	}
	labels := map[string]string{"registry": "src-test"}
	if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_consecutive_refresh_failures", labels); got != 1 {
		t.Fatalf("consecutive refresh failures = %v, want 1 before deactivation", got)
	}
	workerMetric(t, deps.Metrics, "agent_marketplace_registry_last_successful_index_timestamp_seconds", labels)
	if err := scheduleManaged(ctx, deps, "stale-before-pause"); err != nil {
		t.Fatal(err)
	}
	stale, err := deps.MetadataStore.LeaseJob(ctx, "managed-refresh", "stale-worker", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Apply(ctx, "test-mp", admin.Mutation{
		Action: "pause", RegistryID: "src-test", ExpectedRevision: 1,
		Actor:  store.ManagedActor{Issuer: "test", Subject: "operator"},
		Reason: "pause", RequestID: "pause", IdempotencyKey: "pause",
	}); err != nil {
		t.Fatal(err)
	}
	if err := scheduleManaged(ctx, deps, "after-pause"); err != nil {
		t.Fatal(err)
	}
	err = processManagedRefresh(ctx, deps, stale, "stale-worker", func(context.Context, string, string, acquire.Credentials, acquire.Limits, time.Duration, ...string) (*acquire.Result, error) {
		t.Fatal("deactivated registry was acquired")
		return nil, nil
	})
	if !errors.Is(err, ErrManagedSuperseded) {
		t.Fatalf("deactivated registry refresh = %v, want superseded", err)
	}

	for _, family := range collectWorkerMetrics(t, deps.Metrics) {
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "registry" && label.GetValue() == "src-test" {
					t.Fatalf("%s still has a series for deactivated registry %q", family.GetName(), label.GetValue())
				}
			}
		}
	}
	assertWorkerMetricsHaveSafeLabels(t, deps.Metrics, secret)
}

// spec: marketplace-worker-telemetry/removed-or-deactivated-managed-registry-drops-per-registry-series
func TestManagedTelemetryIgnoresStaleRegistryMembership(t *testing.T) {
	ctx := context.Background()
	deps, service := managedFixture(t)
	deps.Metrics = NewMetrics()
	const id = "src-test"
	if err := scheduleManaged(ctx, deps, "before-pause"); err != nil {
		t.Fatal(err)
	}
	workerMetric(t, deps.Metrics, "agent_marketplace_registry_last_successful_index_timestamp_seconds", map[string]string{"registry": id})

	stale := deps
	stale.MetadataStore = &managedPublicationReader{
		Store: deps.MetadataStore.(*sqlite.Store),
		err:   store.ErrNotFound,
		beforeRead: func() {
			// Apply the newer snapshot while the old scheduling pass is sampling publications.
			if _, err := service.Apply(ctx, "test-mp", admin.Mutation{
				Action: "pause", RegistryID: id, ExpectedRevision: 1,
				Actor:  store.ManagedActor{Issuer: "test", Subject: "operator"},
				Reason: "pause", RequestID: "pause", IdempotencyKey: "pause",
			}); err != nil {
				t.Fatal(err)
			}
			if err := scheduleManaged(ctx, deps, "after-pause"); err != nil {
				t.Fatal(err)
			}
			assertNoWorkerRegistrySeries(t, deps.Metrics, id)
		},
	}
	if err := scheduleManaged(ctx, stale, "stale-before-pause"); err != nil {
		t.Fatal(err)
	}
	assertNoWorkerRegistrySeries(t, deps.Metrics, id)
}

// spec: marketplace-worker-telemetry/database-managed-refresh-records-outcome-duration-and-index-timestamp
// spec: marketplace-worker-telemetry/removed-or-deactivated-managed-registry-drops-per-registry-series
func TestManagedTelemetryPublicationReadFailure(t *testing.T) {
	for _, operation := range []string{"schedule", "reconcile"} {
		t.Run(operation, func(t *testing.T) {
			ctx := context.Background()
			deps, _ := managedFixture(t)
			deps.Metrics = NewMetrics()
			id := store.RegistryID("src-test")
			inactiveID := store.RegistryID("inactive")
			indexedAt := time.Date(2024, 2, 3, 4, 5, 6, 0, time.UTC)
			deps.Metrics.TrackRegistry(id)
			deps.Metrics.RecordSuccessfulIndex(id, indexedAt)
			deps.Metrics.RecordRefreshOutcome(id, "failed")
			deps.Metrics.RecordRefreshOutcome(id, "failed")
			deps.Metrics.TrackRegistry(inactiveID)

			var parent store.Job
			if operation == "reconcile" {
				var err error
				parent, err = deps.MetadataStore.LeaseJob(ctx, "managed-reconcile", "worker", time.Minute)
				if err != nil {
					t.Fatal(err)
				}
			}
			base := deps.MetadataStore.(*sqlite.Store)
			deps.MetadataStore = &managedPublicationReader{Store: base, err: errors.New("publication read failed")}

			switch operation {
			case "schedule":
				if err := scheduleManaged(ctx, deps, "publication-read-failure"); err != nil {
					t.Fatalf("scheduleManaged: %v", err)
				}
			case "reconcile":
				if err := processManagedReconcile(ctx, deps, parent, "worker"); err != nil {
					t.Fatalf("processManagedReconcile: %v", err)
				}
			}

			child, err := deps.MetadataStore.LeaseJob(ctx, "managed-refresh", "child", time.Minute)
			if err != nil {
				t.Fatalf("lease managed refresh after %s: %v", operation, err)
			}
			var payload managedRefreshPayload
			if err := json.Unmarshal(child.Payload, &payload); err != nil {
				t.Fatal(err)
			}
			if payload.RegistryID != id {
				t.Fatalf("managed refresh registry ID = %q, want %q", payload.RegistryID, id)
			}
			if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_last_successful_index_timestamp_seconds", map[string]string{"registry": string(id)}); got != unixSeconds(indexedAt) {
				t.Fatalf("index timestamp after publication read failure = %v, want %v", got, unixSeconds(indexedAt))
			}
			if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_consecutive_refresh_failures", map[string]string{"registry": string(id)}); got != 2 {
				t.Fatalf("failure streak after publication read failure = %v, want 2", got)
			}
			assertNoWorkerRegistrySeries(t, deps.Metrics, string(inactiveID))
		})
	}
}

// spec: marketplace-worker-telemetry/database-managed-refresh-records-outcome-duration-and-index-timestamp
func TestManagedTelemetryIgnoresStalePublicationSample(t *testing.T) {
	previous := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	actual := time.Date(2024, 2, 3, 4, 5, 6, 0, time.UTC)
	newer := time.Date(2025, 2, 3, 4, 5, 6, 0, time.UTC)
	for _, tc := range []struct {
		name              string
		observed          time.Time
		readErr           error
		concurrentSuccess bool
		want              int64
	}{
		{name: "older publication cannot replace concurrent success", observed: actual, concurrentSuccess: true, want: newer.Unix()},
		{name: "missing publication cannot reset concurrent success", readErr: store.ErrNotFound, concurrentSuccess: true, want: newer.Unix()},
		{name: "authoritative publication", observed: actual, want: actual.Unix()},
		{name: "missing publication resets timestamp", readErr: store.ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			deps, _ := managedFixture(t)
			deps.Metrics = NewMetrics()
			id := store.RegistryID("src-test")
			deps.Metrics.TrackRegistry(id)
			deps.Metrics.RecordSuccessfulIndex(id, previous)
			publicationReader := &managedPublicationReader{
				Store:       deps.MetadataStore.(*sqlite.Store),
				publication: store.RegistryPublication{Occurrence: store.RegistryOccurrence{OccurredAt: tc.observed}},
				err:         tc.readErr,
			}
			if tc.concurrentSuccess {
				publicationReader.beforeRead = func() {
					deps.Metrics.RecordSuccessfulIndex(id, newer)
				}
			}
			deps.MetadataStore = publicationReader

			if err := scheduleManaged(ctx, deps, "stale-publication-sample"); err != nil {
				t.Fatalf("scheduleManaged: %v", err)
			}
			if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_last_successful_index_timestamp_seconds", map[string]string{"registry": string(id)}); got != float64(tc.want) {
				t.Fatalf("index timestamp after %s = %v, want %v", tc.name, got, tc.want)
			}
			if _, err := deps.MetadataStore.LeaseJob(ctx, "managed-refresh", "worker", time.Minute); err != nil {
				t.Fatalf("lease scheduled refresh after stale sample: %v", err)
			}
		})
	}
}

// spec: marketplace-worker-telemetry/database-managed-refresh-records-outcome-duration-and-index-timestamp
func TestManagedPreflightReadFailureRecordsTrackedRegistry(t *testing.T) {
	for _, tracked := range []bool{true, false} {
		name := "untracked"
		if tracked {
			name = "tracked"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			deps, _ := managedFixture(t)
			deps.Metrics = NewMetrics()
			if err := scheduleManaged(ctx, deps, "preflight-read-failure"); err != nil {
				t.Fatal(err)
			}
			j, err := deps.MetadataStore.LeaseJob(ctx, "managed-refresh", "worker", time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			id := store.RegistryID("src-test")
			indexedAt := time.Date(2024, 2, 3, 4, 5, 6, 0, time.UTC)
			if tracked {
				deps.Metrics.RecordSuccessfulIndex(id, indexedAt)
			} else {
				deps.Metrics.RemoveRegistry(string(id))
			}
			managedConfigErr := errors.New("managed configuration read failed")
			deps.MetadataStore = &managedConfigurationReader{
				Store: deps.MetadataStore.(*sqlite.Store),
				err:   managedConfigErr,
			}
			cloneCalled := false
			err = processManagedRefresh(ctx, deps, j, "worker", func(context.Context, string, string, acquire.Credentials, acquire.Limits, time.Duration, ...string) (*acquire.Result, error) {
				cloneCalled = true
				return nil, nil
			})
			if !errors.Is(err, managedConfigErr) {
				t.Fatalf("processManagedRefresh error = %v, want managed configuration read failure", err)
			}
			if cloneCalled {
				t.Fatal("clone called after managed preflight failed")
			}
			if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_refreshes_total", map[string]string{"trigger": "reconciliation", "outcome": "failed"}); got != 1 {
				t.Fatalf("failed managed refresh aggregate = %v, want 1", got)
			}
			if tracked {
				if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_consecutive_refresh_failures", map[string]string{"registry": string(id)}); got != 1 {
					t.Fatalf("tracked registry failure streak = %v, want 1", got)
				}
				if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_last_successful_index_timestamp_seconds", map[string]string{"registry": string(id)}); got != unixSeconds(indexedAt) {
					t.Fatalf("tracked registry index timestamp = %v, want %v", got, unixSeconds(indexedAt))
				}
			} else {
				assertNoWorkerRegistrySeries(t, deps.Metrics, string(id))
			}
			failed, err := deps.MetadataStore.GetJob(ctx, j.ID)
			if err != nil {
				t.Fatal(err)
			}
			if failed.Status != store.JobStatusFailed {
				t.Fatalf("managed refresh job status = %q, want failed", failed.Status)
			}
		})
	}
}

// spec: marketplace-worker-telemetry/per-registry-consecutive-refresh-failures-alert-identifies-the-failing-registry
func TestStaticObservationReadFailureRecordsConfiguredRegistry(t *testing.T) {
	for _, test := range []struct {
		name       string
		registryID string
		configured bool
		remove     bool
	}{
		{name: "configured", registryID: "src-test", configured: true},
		{name: "unknown", registryID: "unconfigured"},
		{name: "removed during read", registryID: "src-test", configured: true, remove: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newObservationFixture(t, 1)
			f.deps.Metrics = NewMetrics()
			if err := initializeObservationState(f.ctx, f.deps, f.cfg); err != nil {
				t.Fatal(err)
			}
			id := store.RegistryID(test.registryID)
			if test.configured {
				assertNoWorkerMetricSeries(t, f.deps.Metrics, "agent_marketplace_registry_last_successful_index_timestamp_seconds", string(id))
			}
			payload, err := json.Marshal(refreshPayload{
				RegistryID: test.registryID, Generation: "generation", Trigger: "source-change",
			})
			if err != nil {
				t.Fatal(err)
			}
			queued := store.Job{
				ID:   "observation-read-failure-" + store.JobID(test.registryID),
				Kind: "refresh", Payload: payload, MaxAttempts: 1,
				IdempotencyKey: "observation-read-failure-" + test.registryID,
			}
			if err := f.deps.MetadataStore.EnqueueJob(f.ctx, queued); err != nil {
				t.Fatal(err)
			}
			j, err := f.deps.MetadataStore.LeaseJobByID(f.ctx, queued.ID, "static-worker", time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			readErr := errors.New("observation read failed")
			f.deps.MetadataStore = &observationFailureReader{
				MetadataStore: f.deps.MetadataStore,
				err:           readErr,
				beforeRead: func(readID store.RegistryID) {
					if readID != id {
						t.Fatalf("observation read ID = %q, want %q", readID, id)
					}
					if test.remove {
						f.deps.Metrics.RemoveRegistry(string(id))
					}
				},
			}
			if err := processRefreshJob(f.ctx, f.deps, j, "static-worker"); !errors.Is(err, readErr) {
				t.Fatalf("processRefreshJob error = %v, want observation read failure", err)
			}
			if got := workerMetricValue(t, f.deps.Metrics, "agent_marketplace_registry_refreshes_total", map[string]string{"trigger": "source-change", "outcome": "failed"}); got != 1 {
				t.Fatalf("failed static refresh aggregate = %v, want 1", got)
			}
			failed, err := f.deps.MetadataStore.GetJob(f.ctx, j.ID)
			if err != nil {
				t.Fatal(err)
			}
			if failed.Status != store.JobStatusFailed {
				t.Fatalf("static refresh job status = %q, want failed", failed.Status)
			}
			if test.configured && !test.remove {
				if got := workerMetricValue(t, f.deps.Metrics, "agent_marketplace_registry_consecutive_refresh_failures", map[string]string{"registry": string(id)}); got != 1 {
					t.Fatalf("configured registry failure streak = %v, want 1", got)
				}
				assertNoWorkerMetricSeries(t, f.deps.Metrics, "agent_marketplace_registry_last_successful_index_timestamp_seconds", string(id))
			} else {
				assertNoWorkerRegistrySeries(t, f.deps.Metrics, string(id))
			}
		})
	}
}

type managedPublicationReader struct {
	*sqlite.Store
	publication store.RegistryPublication
	err         error
	beforeRead  func()
}

func (s *managedPublicationReader) CurrentRegistryPublication(ctx context.Context, id store.RegistryID) (store.RegistryPublication, error) {
	if s.beforeRead != nil {
		s.beforeRead()
	}
	if s.err != nil {
		return store.RegistryPublication{}, s.err
	}
	return s.publication, nil
}

type managedConfigurationReader struct {
	*sqlite.Store
	err error
}

func (s *managedConfigurationReader) CurrentManagedConfiguration(context.Context, store.MarketplaceID) (store.ManagedChange, error) {
	return store.ManagedChange{}, s.err
}

type observationFailureReader struct {
	store.MetadataStore
	err        error
	beforeRead func(store.RegistryID)
}

func (s *observationFailureReader) GetRegistryObservation(ctx context.Context, id store.RegistryID) (store.RegistryObservation, error) {
	if s.beforeRead != nil {
		s.beforeRead(id)
	}
	return store.RegistryObservation{}, s.err
}

func assertNoWorkerRegistrySeries(t *testing.T, metrics *Metrics, id string) {
	t.Helper()
	for _, family := range collectWorkerMetrics(t, metrics) {
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "registry" && label.GetValue() == id {
					t.Fatalf("%s unexpectedly has a series for registry %q", family.GetName(), id)
				}
			}
		}
	}
}

func assertNoWorkerMetricSeries(t *testing.T, metrics *Metrics, name, id string) {
	t.Helper()
	for _, family := range collectWorkerMetrics(t, metrics) {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.GetMetric() {
			if workerMetricHasLabels(metric, map[string]string{"registry": id}) {
				t.Fatalf("%s unexpectedly has a series for registry %q", family.GetName(), id)
			}
		}
	}
}

func newManagedTelemetryRepo(t *testing.T) (string, string) {
	t.Helper()
	isolateWorkerGit(t)
	repo, cleanup := createTestRepo(t)
	t.Cleanup(cleanup)
	commit, err := testCommit(repo)
	if err != nil {
		t.Fatal(err)
	}
	return repo, commit
}

// spec: marketplace-worker-telemetry/per-registry-consecutive-refresh-failures-alert-identifies-the-failing-registry
func TestStaticRefreshFailuresAccumulateUntilSuccess(t *testing.T) {
	f := newObservationFixture(t, 1)
	f.deps.Metrics = NewMetrics()
	if err := initializeObservationState(f.ctx, f.deps, f.cfg); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	observer := newObserver(f.deps, f.cfg, func() time.Time { return now })
	if err := observer.runCycle(f.ctx); err != nil {
		t.Fatal(err)
	}
	observation, err := f.meta.GetRegistryObservation(f.ctx, store.RegistryID(f.cfg.Registries[0].ID))
	if err != nil {
		t.Fatal(err)
	}
	jobID := observation.ActiveRefreshJobID
	if jobID == "" {
		t.Fatal("initial observation did not request a refresh")
	}
	initial, err := f.meta.LeaseJobByID(f.ctx, jobID, "static-worker", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := processRefreshJob(f.ctx, f.deps, initial, "static-worker"); err != nil {
		t.Fatalf("initial refresh: %v", err)
	}

	id := store.RegistryID(f.cfg.Registries[0].ID)
	gaugeLabels := map[string]string{"registry": string(id)}
	if got := workerMetricValue(t, f.deps.Metrics, "agent_marketplace_registry_consecutive_refresh_failures", gaugeLabels); got != 0 {
		t.Fatalf("consecutive failures after initial success = %v, want 0", got)
	}
	commit := advanceBareBranch(t, f, "main", "static refresh failure")
	generation, err := config.IndexingGeneration(f.cfg, f.cfg.Registries[0])
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(refreshPayload{
		RegistryID: string(id), Commit: commit, Generation: generation, Trigger: "source-change",
	})
	if err != nil {
		t.Fatal(err)
	}
	queueRefresh := func(id string) store.JobID {
		t.Helper()
		j := job.Job{
			ID: store.JobID(id), Kind: "refresh", Payload: payload,
			MaxAttempts: 1, IdempotencyKey: id,
		}
		if err := f.meta.EnqueueJob(f.ctx, j); err != nil {
			t.Fatal(err)
		}
		return j.ID
	}
	f.deps.Clone = func(context.Context, string, string, acquire.Credentials, acquire.Limits, time.Duration, ...string) (*acquire.Result, error) {
		return nil, errors.New("acquisition failure")
	}

	for failure := 1; failure <= 2; failure++ {
		jobID = queueRefresh(fmt.Sprintf("static-consecutive-refresh-%d", failure))
		j, err := f.meta.LeaseJobByID(f.ctx, jobID, "static-worker", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if err := processRefreshJob(f.ctx, f.deps, j, "static-worker"); err == nil {
			t.Fatal("failed static refresh returned nil")
		}
		if got := workerMetricValue(t, f.deps.Metrics, "agent_marketplace_registry_consecutive_refresh_failures", gaugeLabels); got != float64(failure) {
			t.Fatalf("consecutive failures after failure %d = %v, want %d", failure, got, failure)
		}
	}

	f.deps.Clone = nil
	jobID = queueRefresh("static-success-after-failures")
	j, err := f.meta.LeaseJobByID(f.ctx, jobID, "static-worker", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := processRefreshJob(f.ctx, f.deps, j, "static-worker"); err != nil {
		t.Fatalf("successful retry: %v", err)
	}
	if got := workerMetricValue(t, f.deps.Metrics, "agent_marketplace_registry_consecutive_refresh_failures", gaugeLabels); got != 0 {
		t.Fatalf("consecutive failures after successful retry = %v, want 0", got)
	}
}

func collectWorkerMetrics(t *testing.T, metrics *Metrics) []*dto.MetricFamily {
	t.Helper()
	registry := prometheus.NewRegistry()
	registry.MustRegister(metrics.Collectors()...)
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	return families
}

func workerMetric(t *testing.T, metrics *Metrics, name string, labels map[string]string) *dto.Metric {
	t.Helper()
	for _, family := range collectWorkerMetrics(t, metrics) {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.GetMetric() {
			if workerMetricHasLabels(metric, labels) {
				return metric
			}
		}
	}
	t.Fatalf("metric %s with labels %v was not collected", name, labels)
	return nil
}

func workerMetricHasLabels(metric *dto.Metric, want map[string]string) bool {
	for key, value := range want {
		found := false
		for _, label := range metric.GetLabel() {
			if label.GetName() == key && label.GetValue() == value {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func workerMetricValue(t *testing.T, metrics *Metrics, name string, labels map[string]string) float64 {
	t.Helper()
	metric := workerMetric(t, metrics, name, labels)
	if gauge := metric.GetGauge(); gauge != nil {
		return gauge.GetValue()
	}
	if counter := metric.GetCounter(); counter != nil {
		return counter.GetValue()
	}
	t.Fatalf("metric %s is neither a gauge nor a counter", name)
	return 0
}

func workerMetricSampleCount(t *testing.T, metrics *Metrics, name string, labels map[string]string) uint64 {
	t.Helper()
	metric := workerMetric(t, metrics, name, labels)
	if histogram := metric.GetHistogram(); histogram != nil {
		return histogram.GetSampleCount()
	}
	t.Fatalf("metric %s is not a histogram", name)
	return 0
}

func assertWorkerMetricsHaveSafeLabels(t *testing.T, metrics *Metrics, secret string) {
	t.Helper()
	families := collectWorkerMetrics(t, metrics)
	if strings.Contains(fmt.Sprint(families), secret) {
		t.Fatal("worker metrics contain the refresh error")
	}
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				switch label.GetName() {
				case "registry":
					if label.GetValue() != "src-test" {
						t.Fatalf("%s has unexpected registry label %q", family.GetName(), label.GetValue())
					}
				case "trigger":
					if label.GetValue() != "reconciliation" && label.GetValue() != "config-change" && label.GetValue() != "source-change" && label.GetValue() != "manual" && label.GetValue() != "unknown" {
						t.Fatalf("%s has unexpected trigger label %q", family.GetName(), label.GetValue())
					}
				case "outcome":
					if label.GetValue() != "succeeded" && label.GetValue() != "failed" && label.GetValue() != "superseded" &&
						label.GetValue() != "changed" && label.GetValue() != "unchanged" &&
						label.GetValue() != "applied" && label.GetValue() != "rejected" && label.GetValue() != "apply_failed" {
						t.Fatalf("%s has unexpected outcome label %q", family.GetName(), label.GetValue())
					}
				case "operation":
					if label.GetValue() != "observation" && label.GetValue() != "refresh" {
						t.Fatalf("%s has unexpected operation label %q", family.GetName(), label.GetValue())
					}
				case "state":
					if family.GetName() != "agent_marketplace_claude_delivery_plugins" || !slices.Contains([]string{"published", "retired", "skipped", "conflict", "failed"}, label.GetValue()) {
						t.Fatalf("%s has unexpected state label %q", family.GetName(), label.GetValue())
					}
				default:
					t.Fatalf("%s has unexpected worker label %s=%q", family.GetName(), label.GetName(), label.GetValue())
				}
			}
		}
	}
}
