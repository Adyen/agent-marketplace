package telemetry

import (
	"context"
	amconfig "github.com/Adyen/agent-marketplace/internal/config"
	tmcfg "github.com/Adyen/agent-marketplace/internal/telemetry/config"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// spec: telemetry/equivalent-routes-are-delivered-once
func TestExporterDeduplication(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)

	q := NewQueue(filepath.Join(dir, "queue"))
	cache := newExporterCache()

	live, send, err := buildRouteClients("http://127.0.0.1:12345", nil, "", false, "primary", queueSubdirMetrics, nil, q)
	if err != nil {
		t.Fatalf("build clients: %v", err)
	}
	_ = send

	ctx := context.Background()
	key := cacheKeyFor("http://127.0.0.1:12345", nil, "", false, queueSubdirMetrics)

	exp1, _, err := cache.metricExporter(ctx, key, func() (sdkmetric.Exporter, *http.Client, error) {
		e, err := buildMetricExporter(ctx, live, "http://127.0.0.1:12345", nil)
		return e, send, err
	})
	if err != nil {
		t.Fatalf("metric exporter 1: %v", err)
	}

	exp2, _, err := cache.metricExporter(ctx, key, func() (sdkmetric.Exporter, *http.Client, error) {
		e, err := buildMetricExporter(ctx, live, "http://127.0.0.1:12345", nil)
		return e, send, err
	})
	if err != nil {
		t.Fatalf("metric exporter 2: %v", err)
	}

	if exp1 != exp2 {
		t.Fatal("metric exporter cache did not deduplicate")
	}

	diffKey := cacheKeyFor("http://127.0.0.1:99999", nil, "", false, queueSubdirMetrics)
	exp3, _, err := cache.metricExporter(ctx, diffKey, func() (sdkmetric.Exporter, *http.Client, error) {
		live2, send2, _ := buildRouteClients("http://127.0.0.1:99999", nil, "", false, "primary", queueSubdirMetrics, nil, q)
		e, err := buildMetricExporter(ctx, live2, "http://127.0.0.1:99999", nil)
		return e, send2, err
	})
	if err != nil {
		t.Fatalf("different endpoint exporter: %v", err)
	}
	if exp1 == exp3 {
		t.Fatal("different endpoints should not share an exporter")
	}
}

// spec: telemetry/standard-opentelemetry-endpoint-variables-are-ignored
func TestOtelEndpointEnvDoesNotOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:99999")

	var gotRequest atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRequest.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	user := amconfig.Settings{
		Telemetry: &tmcfg.TelemetryConfig{
			Level:    tmcfg.LevelBasic,
			Endpoint: srv.URL,
		},
	}

	state, err := ResolveTelemetryConfig(amconfig.Settings{}, user, "", "")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}

	tel, err := New(context.Background(), state, nil)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	tel.CommandCounter().Add(context.Background(), 1, nil)

	if err := tel.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	if !gotRequest.Load() {
		t.Fatal("expected configured endpoint to be used despite OTEL endpoint env var")
	}
}
