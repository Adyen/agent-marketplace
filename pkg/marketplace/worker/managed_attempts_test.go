package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/acquire"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/admin"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/ingest"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
)

// spec: marketplace-worker-telemetry/database-managed-superseded-refresh-does-not-increment-refresh-failures
func TestManagedPreflightRecordsSupersededWithoutStarted(t *testing.T) {
	ctx := context.Background()
	deps, service := managedFixture(t)
	deps.Metrics = NewMetrics()
	attempts := deps.MetadataStore.(store.ManagedRefreshAttemptStore)
	if err := scheduleManaged(ctx, deps, "prior"); err != nil {
		t.Fatal(err)
	}
	prior, err := deps.MetadataStore.LeaseJob(ctx, "managed-refresh", "prior", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := processManagedRefresh(ctx, deps, prior, "prior", func(context.Context, string, string, acquire.Credentials, acquire.Limits, time.Duration, ...string) (*acquire.Result, error) {
		return nil, ErrManagedRefresh
	}); !errors.Is(err, ErrManagedRefresh) {
		t.Fatal(err)
	}
	before, err := attempts.GetManagedRegistryRefreshState(ctx, "test-mp", "src-test")
	if err != nil {
		t.Fatal(err)
	}
	if err := scheduleManaged(ctx, deps, "stale"); err != nil {
		t.Fatal(err)
	}
	j, err := deps.MetadataStore.LeaseJob(ctx, "managed-refresh", "worker", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Apply(ctx, "test-mp", admin.Mutation{Action: "pause", RegistryID: "src-test", ExpectedRevision: 1, Actor: store.ManagedActor{Issuer: "test", Subject: "operator"}, Reason: "pause", RequestID: "pause", IdempotencyKey: "pause"})
	if err != nil {
		t.Fatal(err)
	}
	err = processManagedRefresh(ctx, deps, j, "worker", func(context.Context, string, string, acquire.Credentials, acquire.Limits, time.Duration, ...string) (*acquire.Result, error) {
		t.Fatal("stale job acquired")
		return nil, nil
	})
	if !errors.Is(err, ErrManagedSuperseded) {
		t.Fatalf("preflight: %v", err)
	}
	events, err := attempts.ListManagedRefreshAttempts(ctx, store.ManagedRefreshAttemptQuery{Marketplace: "test-mp", JobID: j.ID, Limit: 10})
	if err != nil || len(events) != 1 || events[0].Outcome != "superseded" {
		t.Fatalf("events: %+v %v", events, err)
	}
	after, err := attempts.GetManagedRegistryRefreshState(ctx, "test-mp", "src-test")
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("obsolete attempt changed aggregate: %+v %+v %v", before, after, err)
	}
	if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_refreshes_total", map[string]string{"trigger": "reconciliation", "outcome": "failed"}); got != 1 {
		t.Fatalf("failed refresh count after supersession = %v, want 1", got)
	}
	if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_refreshes_total", map[string]string{"trigger": "reconciliation", "outcome": "superseded"}); got != 1 {
		t.Fatalf("superseded refresh count = %v, want 1", got)
	}
	if got := workerMetricValue(t, deps.Metrics, "agent_marketplace_registry_consecutive_refresh_failures", map[string]string{"registry": "src-test"}); got != 1 {
		t.Fatalf("consecutive refresh failures after supersession = %v, want 1", got)
	}
	terminal, err := attempts.GetManagedRefreshJob(ctx, "test-mp", j.ID)
	if err != nil || !terminal.Terminal {
		t.Fatalf("job not terminal: %+v %v", terminal, err)
	}
}

func TestManagedManualReindexAuditAttribution(t *testing.T) {
	ctx := context.Background()
	deps, _ := managedFixture(t)
	deps.ReindexActor = store.ManagedActor{Issuer: "test-cli", Subject: "operator-123"}
	view, err := managedView(ctx, deps)
	if err != nil {
		t.Fatal(err)
	}
	id, err := enqueueManagedReindex(ctx, deps, view, view.Snapshot.Registries[0])
	if err != nil {
		t.Fatal(err)
	}
	j, err := deps.MetadataStore.LeaseJobByID(ctx, id, "worker", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	err = processManagedRefresh(ctx, deps, j, "worker", func(context.Context, string, string, acquire.Credentials, acquire.Limits, time.Duration, ...string) (*acquire.Result, error) {
		return nil, errors.New("private acquisition diagnostic")
	})
	if !errors.Is(err, ErrManagedRefresh) {
		t.Fatalf("refresh result: %v", err)
	}
	events, err := deps.MetadataStore.(store.ManagedRefreshAttemptStore).ListManagedRefreshAttempts(ctx, store.ManagedRefreshAttemptQuery{Marketplace: "test-mp", JobID: id, Limit: 10})
	if err != nil || len(events) != 2 {
		t.Fatalf("attempts: %+v %v", events, err)
	}
	event := events[0]
	if event.Actor != deps.ReindexActor || event.ChangeOperation != "reindex" || event.Operation != "reconcile" || event.ParentJobID == "" || event.RequestID == "" || event.ConfigurationRevision != 2 || event.Outcome != "failed" {
		t.Fatalf("missing audited attribution: %+v", event)
	}
	parent, err := deps.MetadataStore.GetJob(ctx, event.ParentJobID)
	if err != nil || parent.Status != store.JobStatusCompleted {
		t.Fatalf("manual parent left pending: %+v %v", parent, err)
	}
	if _, err := deps.MetadataStore.LeaseJob(ctx, "managed-refresh", "unexpected", time.Minute); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("parent duplicated child: %v", err)
	}
}

// spec: marketplace-publication/acquisition-failure-records-a-sanitized-cause
func TestManagedAcquisitionFailureRecordsSanitizedCause(t *testing.T) {
	ctx := context.Background()
	deps, _ := managedFixture(t)
	capture := &capturedWorkerLogs{}
	previous := slog.Default()
	slog.SetDefault(slog.New(capture))
	t.Cleanup(func() { slog.SetDefault(previous) })
	if err := scheduleManaged(ctx, deps, "scheduled"); err != nil {
		t.Fatal(err)
	}
	j, err := deps.MetadataStore.LeaseJob(ctx, "managed-refresh", "worker", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	err = processManagedRefresh(ctx, deps, j, "worker", func(context.Context, string, string, acquire.Credentials, acquire.Limits, time.Duration, ...string) (*acquire.Result, error) {
		return nil, errors.New("raw git output: credential=hunter2 stderr trace")
	})
	if !errors.Is(err, ErrManagedRefresh) {
		t.Fatalf("refresh result: %v", err)
	}
	events, err := deps.MetadataStore.(store.ManagedRefreshAttemptStore).ListManagedRefreshAttempts(ctx, store.ManagedRefreshAttemptQuery{Marketplace: "test-mp", JobID: j.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var failed *store.ManagedRefreshAttempt
	for i := range events {
		if events[i].Outcome == "failed" {
			failed = &events[i]
		}
	}
	if failed == nil {
		t.Fatalf("no failed attempt recorded: %+v", events)
	}
	if failed.FailureCode != "acquisition/scheduled" {
		t.Fatalf("failure code = %q", failed.FailureCode)
	}
	if failed.FailureCause == "" || strings.Contains(failed.FailureCause, "credential=hunter2") || strings.Contains(failed.FailureCause, "stderr") {
		t.Fatalf("failure cause leaked raw output: %q", failed.FailureCause)
	}
	found := false
	for _, record := range capture.records {
		if !strings.Contains(record.Message, "managed refresh attempt failed") {
			continue
		}
		var code, cause string
		record.Attrs(func(a slog.Attr) bool {
			if a.Key == "failure_code" {
				code = a.Value.String()
			}
			if a.Key == "cause" {
				cause = a.Value.String()
			}
			return true
		})
		if code == failed.FailureCode && cause == failed.FailureCause {
			found = true
		}
	}
	if !found {
		t.Fatal("worker log line did not carry the recorded failure code and cause")
	}
}

type capturedWorkerLogs struct {
	records []slog.Record
}

func (h *capturedWorkerLogs) Enabled(context.Context, slog.Level) bool { return true }
func (h *capturedWorkerLogs) Handle(_ context.Context, r slog.Record) error {
	h.records = append(h.records, r)
	return nil
}
func (h *capturedWorkerLogs) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *capturedWorkerLogs) WithGroup(string) slog.Handler      { return h }

// spec: marketplace-publication/managed-revision-build-failure-records-a-sanitized-cause-without-leaking-secrets
func TestManagedBuildFailuresRecordSanitizedCause(t *testing.T) {
	const code = "artifact_verification/scheduled"
	const token = "ghp_build_secret"
	const credentials = "build-user:build-password"
	const stderr = "raw command stderr"
	repo, cleanup := createTestRepo(t)
	defer cleanup()
	commit, err := testCommit(repo)
	if err != nil {
		t.Fatal(err)
	}
	buildDir := filepath.Join(t.TempDir(), token)
	if err := os.Mkdir(buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".agents", filepath.Join(buildDir, ".agents")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, dir, cause string
		readError        error
	}{
		{name: "build", dir: buildDir, cause: "registry revision build failed: filesystem error"},
		{
			name: "reuse", dir: repo, cause: "stored archive reuse failed: permission denied",
			readError: fmt.Errorf("https://%s@example.invalid %s %s\n%s\n%s: %w",
				credentials, token, repo, stderr, strings.Repeat("raw output ", 100), fs.ErrPermission),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			deps, _ := managedFixture(t)
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })
			if err := scheduleManaged(ctx, deps, "scheduled"); err != nil {
				t.Fatal(err)
			}
			j, err := deps.MetadataStore.LeaseJob(ctx, "managed-refresh", "worker", time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			workDeps := deps
			if tc.readError != nil {
				workDeps.MetadataStore = failingArchiveLookup{deps.MetadataStore.(*sqlite.Store), tc.readError}
			}
			err = processManagedRefresh(ctx, workDeps, j, "worker", func(context.Context, string, string, acquire.Credentials, acquire.Limits, time.Duration, ...string) (*acquire.Result, error) {
				return &acquire.Result{Dir: tc.dir, Commit: commit}, nil
			})
			if !errors.Is(err, ErrManagedRefresh) {
				t.Fatalf("refresh result: %v, want ErrManagedRefresh", err)
			}

			attempts, body := readAdminAttempts(t, deps, j.ID)
			for _, forbidden := range []string{token, credentials, buildDir, repo, stderr, "raw output"} {
				if strings.Contains(body, forbidden) || strings.Contains(logs.String(), forbidden) {
					t.Errorf("raw failure detail %q reached admin attempts or worker logs", forbidden)
				}
			}
			var persisted store.ManagedRefreshAttempt
			for _, attempt := range attempts {
				if attempt.Outcome == "failed" {
					persisted = attempt
				}
			}
			if persisted.FailureCode != code || persisted.FailureCause != tc.cause {
				t.Errorf("persisted failure = %q / %q, want %q / %q", persisted.FailureCode, persisted.FailureCause, code, tc.cause)
			}
			decoder := json.NewDecoder(&logs)
			var warning bool
			for decoder.More() {
				var entry struct {
					Level string `json:"level"`
					Code  string `json:"failure_code"`
					Cause string `json:"cause"`
				}
				if err := decoder.Decode(&entry); err != nil {
					t.Fatal(err)
				}
				if entry.Level == "WARN" && entry.Code == code {
					warning = true
					if entry.Cause != tc.cause {
						t.Errorf("worker warning cause = %q, want %q", entry.Cause, tc.cause)
					}
				}
			}
			if !warning {
				t.Errorf("no worker warning with code %q", code)
			}
		})
	}
}

type failingArchiveLookup struct {
	*sqlite.Store
	err error
}

func (s failingArchiveLookup) GetResourceRevision(context.Context, store.ResourceCoordinate, store.RevisionDigest) (store.AssessedResourceRevision, error) {
	return store.AssessedResourceRevision{}, s.err
}

// spec: marketplace-publication/failed-publication-records-the-conflict-cause
func TestManagedPublicationConflictRecordsCause(t *testing.T) {
	ctx := context.Background()
	deps, _ := managedFixture(t)
	capture := &capturedWorkerLogs{}
	previous := slog.Default()
	slog.SetDefault(slog.New(capture))
	t.Cleanup(func() { slog.SetDefault(previous) })

	repo, cleanup := createTestRepo(t)
	defer cleanup()
	commit, err := testCommit(repo)
	if err != nil {
		t.Fatal(err)
	}
	view, err := managedView(ctx, deps)
	if err != nil {
		t.Fatal(err)
	}
	cfg, registry := managedInputs(deps, view, view.Snapshot.Registries[0])
	revision, err := ingest.BuildRegistryRevision(ctx, cfg, store.MarketplaceID(deps.Config.Instance.ID), registry, repo, commit)
	if err != nil || len(revision.Resources) == 0 {
		t.Fatalf("build seeded revision: %v", err)
	}
	if err := deps.MetadataStore.PutRegistry(ctx, store.Registry{ID: registry.ID, Slug: registry.Slug, Ref: registry.Ref, Acquisition: registry.Acquisition, Listed: true}); err != nil {
		t.Fatal(err)
	}
	for _, resource := range revision.Resources {
		conflicting := resource
		conflicting.License = "Apache-2.0"
		if err := deps.MetadataStore.PutResourceRevision(ctx, conflicting); err != nil {
			t.Fatalf("seed conflicting revision: %v", err)
		}
	}
	if err := scheduleManaged(ctx, deps, "conflict"); err != nil {
		t.Fatal(err)
	}
	j, err := deps.MetadataStore.LeaseJob(ctx, "managed-refresh", "worker", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	err = processManagedRefresh(ctx, deps, j, "worker", func(context.Context, string, string, acquire.Credentials, acquire.Limits, time.Duration, ...string) (*acquire.Result, error) {
		return &acquire.Result{Dir: repo, Commit: commit}, nil
	})
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("refresh result: %v, want ErrConflict", err)
	}

	attempts := deps.MetadataStore.(store.ManagedRefreshAttemptStore)
	events, err := attempts.ListManagedRefreshAttempts(ctx, store.ManagedRefreshAttemptQuery{Marketplace: "test-mp", JobID: j.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var failed *store.ManagedRefreshAttempt
	for i := range events {
		if events[i].Outcome == "failed" {
			failed = &events[i]
		}
	}
	if failed == nil {
		t.Fatalf("no failed attempt recorded: %+v", events)
	}
	if failed.FailureCode != "publication_conflict/scheduled" || failed.FailureCause == "" {
		t.Fatalf("failed attempt missing conflict code/cause: %+v", failed)
	}

	found := false
	for _, record := range capture.records {
		if !strings.Contains(record.Message, "managed refresh attempt failed") {
			continue
		}
		var code, cause string
		record.Attrs(func(a slog.Attr) bool {
			if a.Key == "failure_code" {
				code = a.Value.String()
			}
			if a.Key == "cause" {
				cause = a.Value.String()
			}
			return true
		})
		if code == failed.FailureCode && cause == failed.FailureCause {
			found = true
		}
	}
	if !found {
		t.Fatal("worker log line did not carry the recorded failure code and cause")
	}

	adminAttempts, body := readAdminAttempts(t, deps, j.ID)
	adminFound := false
	for _, attempt := range adminAttempts {
		if attempt.Outcome == "failed" && attempt.FailureCode == failed.FailureCode && attempt.FailureCause == failed.FailureCause {
			adminFound = true
		}
	}
	if !adminFound {
		t.Fatalf("admin surface did not expose the persisted failure: %s", body)
	}
}

func readAdminAttempts(t *testing.T, deps Deps, jobID store.JobID) ([]store.ManagedRefreshAttempt, string) {
	t.Helper()
	deps.Config.Admin = config.Administration{Enabled: true, TrustedProxies: []string{"127.0.0.1/32"}, Origin: "https://market.example", Issuer: "test", SubjectHeader: "X-Test-Subject", GroupsHeader: "X-Test-Groups", AdminGroups: []string{"operators"}}
	handler := api.NewServer(deps.Config, deps.MetadataStore, deps.BlobStore).PublicHandler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/admin/attempts?job_id="+string(jobID), nil)
	request.RemoteAddr = "127.0.0.1:12345"
	request.Header.Set("Origin", "https://market.example")
	request.Header.Set("X-Marketplace-Admin", "1")
	request.Header.Set("X-Test-Subject", "operator")
	request.Header.Set("X-Test-Groups", `["operators"]`)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("admin attempts status/body = %d/%s", response.Code, response.Body.String())
	}
	var body struct {
		Attempts []store.ManagedRefreshAttempt `json:"attempts"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Attempts, response.Body.String()
}

// spec: marketplace-publication/failed-publication-records-the-conflict-cause
func TestManagedFailureClassifiesPublicationConflict(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		op    string
		code  string
	}{
		{"conflict", fmt.Errorf("stage: %w", store.ErrConflict), "scheduled", "publication_conflict/scheduled"},
		{"conflict-manual", store.ErrConflict, "manual-reindex", "publication_conflict/manual-reindex"},
		{"fence", store.ErrPublicationFence, "scheduled", "publication_fence"},
		{"acquisition", fmt.Errorf("clone: %w", ErrManagedAcquire), "scheduled", "acquisition/scheduled"},
		{"superseded", ErrManagedSuperseded, "scheduled", "superseded"},
		{"internal", errors.New("boom"), "scheduled", "internal/scheduled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := managedFailure(tc.cause, tc.op)
			if failure.Code != tc.code || failure.Cause == "" {
				t.Fatalf("managedFailure = %+v, want code %q", failure, tc.code)
			}
			for _, bad := range []string{tc.cause.Error(), "\x00", "\n"} {
				if strings.Contains(failure.Cause, bad) && bad != "" {
					t.Fatalf("cause leaked raw error text: %q", failure.Cause)
				}
			}
		})
	}
}
