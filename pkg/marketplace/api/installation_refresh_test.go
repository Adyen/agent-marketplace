package api

import (
	"context"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func blockedHandler(release <-chan struct{}, respond func(http.ResponseWriter, *http.Request)) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
			respond(w, r)
		case <-r.Context().Done():
		}
	}
}

// spec: marketplace-api/fresh-last-good-counts-survive-a-failed-proactive-refresh
func TestInstallationSuccessfulRefreshReplacesStaleSnapshot(t *testing.T) {
	fixture := newMetricsFixture(t, func() string { return prometheusVector(adoptionSamples(), adoptionFixedNow) })
	reader := newTestReader(t, fixture)
	now := adoptionFixedNow
	reader.now = func() time.Time { return now }
	registries := adoptionTestRegistries()
	if _, err := reader.refresh(context.Background(), registries); err != nil {
		t.Fatalf("refresh() error = %v", err)
	}
	now = adoptionFixedNow.Add(reader.timing.MaxAge + time.Minute)
	if _, fresh := reader.lookup(registries); fresh {
		t.Fatal("snapshot still fresh past max_age")
	}
	if _, err := reader.refresh(context.Background(), registries); err != nil {
		t.Fatalf("refresh() after expiry error = %v", err)
	}
	if counts, fresh := reader.lookup(registries); counts == nil || !fresh {
		t.Fatalf("successful refresh did not replace the stale snapshot: %+v, %v", counts, fresh)
	}
}

// spec: marketplace-api/registry-identity-and-inventory-expiry-prevent-unsafe-counts
func TestInstallationRefreshRejectsExpiredCandidate(t *testing.T) {
	fixture := newMetricsFixture(t, func() string { return prometheusVector(adoptionSamples(), adoptionFixedNow) })
	reader := newTestReader(t, fixture)
	calls := &atomic.Int32{}
	reader.now = func() time.Time {
		if calls.Add(1) == 1 {
			return adoptionFixedNow
		}
		return adoptionFixedNow.Add(10 * time.Minute)
	}
	if _, err := reader.refresh(context.Background(), adoptionTestRegistries()); err == nil {
		t.Fatal("refresh() published a candidate already expired at publication")
	}
	if _, ok := reader.lookup(adoptionTestRegistries()); ok {
		t.Fatal("expired candidate was published to the snapshot")
	}
}

// spec: marketplace-api/background-scheduling-coalesces-hints-and-respects-backoff
// spec: marketplace-api/refresh-health-distinguishes-attempts-from-search-fallback
func TestInstallationAttemptSchedulesFromEvaluationTime(t *testing.T) {
	metrics := newServerMetrics(nil)
	fixture := newMetricsFixture(t, func() string { return prometheusVector(adoptionSamples(), adoptionFixedNow) })
	fixture.handler.Store(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(operandVector(prometheusVector(adoptionSamples(), adoptionFixedNow), r.Form.Get("query"))))
	})
	reader := newTestReader(t, fixture)
	reader.metrics = metrics
	reader.timing.Interval = 4 * time.Minute
	reader.timing.Jitter = 0
	registries := adoptionTestRegistries()
	base := adoptionFixedNow
	var now atomic.Int64
	now.Store(base.UnixNano())
	reader.now = func() time.Time { return time.Unix(0, now.Load()) }
	index := func(context.Context) (map[store.RegistryID]store.Registry, error) {
		now.Store(base.Add(time.Second).UnixNano())
		return registries, nil
	}
	fixture.handler.Store(func(w http.ResponseWriter, r *http.Request) {
		now.Store(base.Add(2 * time.Second).UnixNano())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(operandVector(prometheusVector(adoptionSamples(), adoptionFixedNow), r.Form.Get("query"))))
	})

	delay := reader.attempt(context.Background(), index, false)
	wantWake := base.Add(time.Second).Add(reader.timing.Interval)
	if !reader.nextWake.Equal(wantWake) {
		t.Fatalf("nextWake = %v, want evaluation time + interval = %v", reader.nextWake, wantWake)
	}
	if want := wantWake.Sub(base.Add(2 * time.Second)); delay != want {
		t.Fatalf("attempt delay = %v, want %v", delay, want)
	}
	if got := testutil.ToFloat64(metrics.installationLastSuccess); got != float64(base.Add(time.Second).Unix()) {
		t.Fatalf("last-success gauge = %v, want evaluation timestamp %v", got, base.Add(time.Second).Unix())
	}

	reader.timing.Jitter = 30 * time.Second
	now.Store(base.UnixNano())
	reader.attempt(context.Background(), index, false)
	low := base.Add(time.Second).Add(reader.timing.Interval)
	high := low.Add(reader.timing.Jitter)
	if reader.nextWake.Before(low) || reader.nextWake.After(high) {
		t.Fatalf("jittered nextWake = %v, want within [%v, %v]", reader.nextWake, low, high)
	}
}

// spec: marketplace-api/timing-overrides-and-explicit-zero-jitter-are-honored
func TestInstallationTimeoutOverrideBoundsBackendRequest(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	fixture := newMetricsFixture(t, func() string { return prometheusVector(adoptionSamples(), adoptionFixedNow) })
	fixture.handler.Store(blockedHandler(release, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	timeout := config.Duration(100 * time.Millisecond)
	reader := newInstallationMetricsReader(config.InstallationMetrics{URL: fixture.server.URL, Timeout: &timeout}, "mp")
	reader.now = func() time.Time { return adoptionFixedNow }
	if reader.client.Timeout != 100*time.Millisecond {
		t.Fatalf("reader client timeout = %v, want 100ms", reader.client.Timeout)
	}

	start := time.Now()
	if _, err := reader.refresh(context.Background(), adoptionTestRegistries()); err == nil {
		t.Fatal("refresh() against a blocked backend returned nil error")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("refresh() exceeded the configured timeout: %v", elapsed)
	}
	if hits := fixture.hits.Load(); hits != adoptionRefreshRequests {
		t.Fatalf("metrics endpoint hits = %d, want %d", hits, adoptionRefreshRequests)
	}
}
