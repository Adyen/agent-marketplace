package telemetry

import (
	"context"
	amconfig "github.com/Adyen/agent-marketplace/internal/config"
	tmcfg "github.com/Adyen/agent-marketplace/internal/telemetry/config"
	metricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricpb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
)

// spec: telemetry/inventory-is-detailed-primary-only
func TestInventoryRoutesOnlyToDetailedPrimary(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	var primaryMu, communityMu sync.Mutex
	var primaryNames, communityNames []string
	primary := metricNamesServer(t, &primaryMu, &primaryNames)
	defer primary.Close()
	community := metricNamesServer(t, &communityMu, &communityNames)
	defer community.Close()

	user := amconfig.Settings{Telemetry: &tmcfg.TelemetryConfig{
		Level:              tmcfg.LevelDetailed,
		Endpoint:           primary.URL,
		CommunityReporting: boolPtr(true),
	}}
	state, err := ResolveTelemetryConfig(amconfig.Settings{}, user, community.URL, "")
	if err != nil {
		t.Fatalf("resolve telemetry: %v", err)
	}
	if state.CommunityReportingFoldedIntoPrimary {
		t.Fatal("test requires independent routes")
	}

	ctx := context.Background()
	tel, err := New(ctx, state, nil)
	if err != nil {
		t.Fatalf("new telemetry: %v", err)
	}
	tel.CommandCounter().Add(ctx, 1, map[string]string{"command.name": "sync"})
	tel.CommandDuration().Record(ctx, 42, map[string]string{"command.name": "sync"})
	tel.RecordInventory(ctx, InventorySnapshot{
		Fingerprint:  "abc123",
		Harnesses:    "claude,factory",
		HarnessScope: "repo",
		Registries: []InventoryRegistry{{
			ID: "github.com/adyen/example", Location: "https://github.com/Adyen/example.git",
			Path: "catalog", Ref: "main", ConfigScope: "organization", Required: true, Default: true,
		}},
		Resources: []InventoryResource{{
			RegistryID: "github.com/adyen/example", RegistryLocation: "https://github.com/Adyen/example.git",
			RegistryPath: "catalog", RegistryRef: "main", Kind: "skill", Name: "review",
			ConfigScope: "repo", Required: true,
		}},
	})
	if err := tel.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	primaryMu.Lock()
	gotPrimary := append([]string(nil), primaryNames...)
	primaryMu.Unlock()
	communityMu.Lock()
	gotCommunity := append([]string(nil), communityNames...)
	communityMu.Unlock()
	sort.Strings(gotPrimary)
	sort.Strings(gotCommunity)

	wantPrimary := []string{
		string(tmcfg.CommandCounterName),
		string(tmcfg.CommandDurationName),
		string(tmcfg.InventoryRegistryName),
		string(tmcfg.InventoryResourceName),
		string(tmcfg.InventorySnapshotName),
	}
	sort.Strings(wantPrimary)
	if !equalStrings(gotPrimary, wantPrimary) {
		t.Fatalf("primary metrics = %v, want %v", gotPrimary, wantPrimary)
	}
	wantCommunity := []string{string(tmcfg.CommandCounterName), string(tmcfg.CommandDurationName)}
	sort.Strings(wantCommunity)
	if !equalStrings(gotCommunity, wantCommunity) {
		t.Fatalf("community metrics = %v, want basic command metrics only %v", gotCommunity, wantCommunity)
	}
}

// spec: telemetry/oversized-inventory-is-omitted-whole
func TestInventoryBoundsContract(t *testing.T) {
	if MaxInventoryRegistries != 1_000 || MaxInventoryResources != 10_000 || MaxInventoryAttributeBytes != 512 {
		t.Fatalf("inventory bounds = %d/%d/%d", MaxInventoryRegistries, MaxInventoryResources, MaxInventoryAttributeBytes)
	}
	if InventoryCardinalityLimit <= MaxInventoryResources {
		t.Fatalf("inventory cardinality limit = %d, must preserve %d resources plus overflow capacity", InventoryCardinalityLimit, MaxInventoryResources)
	}

	within := InventorySnapshot{
		Fingerprint: strings.Repeat("é", MaxInventoryAttributeBytes/len("é")),
		Registries:  make([]InventoryRegistry, MaxInventoryRegistries),
		Resources:   make([]InventoryResource, MaxInventoryResources),
	}
	if !InventorySnapshotWithinBounds(within) {
		t.Fatal("snapshot exactly at count and UTF-8 byte bounds was rejected")
	}
	tooManyRegistries := within
	tooManyRegistries.Registries = make([]InventoryRegistry, MaxInventoryRegistries+1)
	if InventorySnapshotWithinBounds(tooManyRegistries) {
		t.Fatal("snapshot above registry bound was accepted")
	}
	tooManyResources := within
	tooManyResources.Resources = make([]InventoryResource, MaxInventoryResources+1)
	if InventorySnapshotWithinBounds(tooManyResources) {
		t.Fatal("snapshot above resource bound was accepted")
	}
	tooLong := within
	tooLong.Fingerprint += "é"
	if InventorySnapshotWithinBounds(tooLong) {
		t.Fatal("snapshot above UTF-8 byte bound was accepted")
	}
}

// spec: marketplace-api/hosted-wire-identity-survives-detailed-export
func TestInventorySourceIdentityAttributesAreDetailedAndPointScoped(t *testing.T) {
	for _, test := range []struct {
		level         string
		wantInventory bool
	}{
		{level: tmcfg.LevelDetailed, wantInventory: true},
		{level: tmcfg.LevelBasic},
		{level: tmcfg.LevelOff},
	} {
		t.Run(test.level, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			srv, captured := inventoryMetricsCaptureServer(t)
			user := amconfig.Settings{Telemetry: &tmcfg.TelemetryConfig{Level: test.level, Endpoint: srv.URL}}
			state, err := ResolveTelemetryConfig(amconfig.Settings{}, user, "", "")
			if err != nil {
				t.Fatalf("resolve telemetry: %v", err)
			}
			tel, err := New(context.Background(), state, nil)
			if err != nil {
				t.Fatalf("new telemetry: %v", err)
			}
			snapshot := inventorySnapshotWithHostedIdentity(nil, func(resource *InventoryResource) {
				resource.Name = "café"
			})
			tel.RecordInventory(context.Background(), snapshot)
			if err := tel.Shutdown(context.Background()); err != nil {
				t.Fatalf("shutdown: %v", err)
			}

			req := captured()
			if !test.wantInventory {
				if req != nil {
					t.Fatalf("%s telemetry exported inventory", test.level)
				}
				return
			}
			if req == nil {
				t.Fatal("detailed telemetry did not export inventory")
			}
			snapshotMetric := findMetric(req, string(tmcfg.InventorySnapshotName))
			if snapshotMetric == nil {
				t.Fatal("snapshot metric missing")
			}
			snapshotAttrs := stringAttributes(snapshotMetric.GetGauge().GetDataPoints()[0].GetAttributes())
			_, hasSourceKind := snapshotAttrs["source.kind"]
			_, hasMarketplaceID := snapshotAttrs["marketplace.id"]
			if hasSourceKind || hasMarketplaceID {
				t.Fatalf("snapshot point gained resource identity labels: %v", snapshotAttrs)
			}

			registryPoints := findMetric(req, string(tmcfg.InventoryRegistryName)).GetGauge().GetDataPoints()
			resourcePoints := findMetric(req, string(tmcfg.InventoryResourceName)).GetGauge().GetDataPoints()
			if len(registryPoints) != 2 || len(resourcePoints) != 2 {
				t.Fatalf("registry/resource points = %d/%d, want one legacy and one hosted", len(registryPoints), len(resourcePoints))
			}
			registryByID := make(map[string]map[string]string, len(registryPoints))
			for _, point := range registryPoints {
				attrs := stringAttributes(point.GetAttributes())
				registryByID[attrs["registry.id"]] = attrs
			}
			resourceByName := make(map[string]map[string]string, len(resourcePoints))
			for _, point := range resourcePoints {
				attrs := stringAttributes(point.GetAttributes())
				resourceByName[attrs["resource.name"]] = attrs
			}
			for _, attrs := range []map[string]string{registryByID["github.com/adyen/legacy"], resourceByName["legacy-review"]} {
				_, hasSourceKind := attrs["source.kind"]
				_, hasMarketplaceID := attrs["marketplace.id"]
				if attrs == nil || hasSourceKind || hasMarketplaceID {
					t.Fatalf("legacy point gained hosted identity labels: %v", attrs)
				}
			}
			for _, attrs := range []map[string]string{registryByID["awesome-ai"], resourceByName["café"]} {
				if attrs == nil || attrs["source.kind"] != "marketplace" || attrs["marketplace.id"] != "adyen" {
					t.Fatalf("hosted point identity = %v", attrs)
				}
			}
			for id, attrs := range registryByID {
				if attrs["config.fingerprint"] != snapshotAttrs["config.fingerprint"] {
					t.Fatalf("registry point %q fingerprint = %q, want snapshot fingerprint %q", id, attrs["config.fingerprint"], snapshotAttrs["config.fingerprint"])
				}
			}
			for name, attrs := range resourceByName {
				if attrs["config.fingerprint"] != snapshotAttrs["config.fingerprint"] {
					t.Fatalf("resource point %q fingerprint = %q, want snapshot fingerprint %q", name, attrs["config.fingerprint"], snapshotAttrs["config.fingerprint"])
				}
			}
		})
	}
}

func inventorySnapshotWithHostedIdentity(registryMutation func(*InventoryRegistry), resourceMutation func(*InventoryResource)) InventorySnapshot {
	snapshot := InventorySnapshot{
		Fingerprint: strings.Repeat("a", 64), Harnesses: "factory", HarnessScope: "repo",
		Registries: []InventoryRegistry{
			{ID: "github.com/adyen/legacy", Location: "https://github.com/Adyen/legacy.git", ConfigScope: "repo"},
			{ID: "awesome-ai", SourceKind: InventorySourceMarketplace, MarketplaceID: "adyen", Location: "marketplace", ConfigScope: "repo"},
		},
		Resources: []InventoryResource{
			{RegistryID: "github.com/adyen/legacy", RegistryLocation: "https://github.com/Adyen/legacy.git", Kind: "skill", Name: "legacy-review", ConfigScope: "repo"},
			{RegistryID: "awesome-ai", SourceKind: InventorySourceMarketplace, MarketplaceID: "adyen", RegistryLocation: "marketplace", Kind: "skill", Name: "canonical-review", ConfigScope: "repo"},
		},
	}
	if registryMutation != nil {
		registryMutation(&snapshot.Registries[1])
	}
	if resourceMutation != nil {
		resourceMutation(&snapshot.Resources[1])
	}
	return snapshot
}

func inventoryMetricsCaptureServer(t *testing.T) (*httptest.Server, func() *metricspb.ExportMetricsServiceRequest) {
	t.Helper()
	var mu sync.Mutex
	var captured *metricspb.ExportMetricsServiceRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/metrics" {
			w.WriteHeader(http.StatusOK)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read metrics: %v", err)
			w.WriteHeader(http.StatusOK)
			return
		}
		var req metricspb.ExportMetricsServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			t.Errorf("unmarshal metrics: %v", err)
			w.WriteHeader(http.StatusOK)
			return
		}
		if findMetric(&req, string(tmcfg.InventorySnapshotName)) != nil || findMetric(&req, string(tmcfg.InventoryOmissionsName)) != nil {
			mu.Lock()
			captured = &req
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, func() *metricspb.ExportMetricsServiceRequest {
		mu.Lock()
		defer mu.Unlock()
		return captured
	}
}

func metricNamesServer(t *testing.T, mu *sync.Mutex, names *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/metrics" {
			w.WriteHeader(http.StatusOK)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read metrics: %v", err)
		}
		var req metricspb.ExportMetricsServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			t.Errorf("unmarshal metrics: %v", err)
		}
		mu.Lock()
		for _, rm := range req.ResourceMetrics {
			for _, sm := range rm.ScopeMetrics {
				for _, metric := range sm.Metrics {
					*names = append(*names, metric.Name)
				}
			}
		}
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
}

func findMetric(req *metricspb.ExportMetricsServiceRequest, name string) *metricpb.Metric {
	for _, rm := range req.ResourceMetrics {
		for _, sm := range rm.ScopeMetrics {
			for _, metric := range sm.Metrics {
				if metric.Name == name {
					return metric
				}
			}
		}
	}
	return nil
}

func stringAttributes(attrs []*commonpb.KeyValue) map[string]string {
	out := make(map[string]string, len(attrs))
	for _, attr := range attrs {
		out[attr.Key] = attr.Value.GetStringValue()
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
