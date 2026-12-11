package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sync/atomic"
	"testing"
	"time"
)

type metricsRequest struct {
	Form        url.Values
	Auth        string
	Path        string
	Method      string
	ContentType string
}

type metricsFixture struct {
	server   *httptest.Server
	hits     *atomic.Int32
	requests chan metricsRequest
	handler  *atomic.Value // func(w http.ResponseWriter, r *http.Request)
}

func newMetricsFixture(t *testing.T, payload func() string) *metricsFixture {
	t.Helper()
	fixture := &metricsFixture{
		hits:     &atomic.Int32{},
		requests: make(chan metricsRequest, 1024),
		handler:  &atomic.Value{},
	}
	fixture.handler.Store(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, operandVector(payload(), r.Form.Get("query")))
	})
	fixture.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.hits.Add(1)
		_ = r.ParseForm()
		fixture.requests <- metricsRequest{Form: r.Form, Auth: r.Header.Get("Authorization"), Path: r.URL.Path, Method: r.Method, ContentType: r.Header.Get("Content-Type")}
		fixture.handler.Load().(func(http.ResponseWriter, *http.Request))(w, r)
	}))
	t.Cleanup(fixture.server.Close)
	return fixture
}

var operandInventoryType = regexp.MustCompile(`"inventory_type", "([a-z_]+)"`)

// operandVector answers one operand request the way the backend would: only the rows of the
// requested inventory_type. Bodies that are not a vector of inventory rows pass through unchanged.
func operandVector(body, query string) string {
	type row struct {
		Metric map[string]string `json:"metric"`
		Value  []any             `json:"value"`
	}
	var decoded struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []row  `json:"result"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(body), &decoded) != nil || decoded.Status != "success" || decoded.Data.ResultType != "vector" || len(decoded.Data.Result) == 0 {
		return body
	}
	match := operandInventoryType.FindStringSubmatch(query)
	rows := make([]row, 0, len(decoded.Data.Result))
	for _, entry := range decoded.Data.Result {
		inventoryType, ok := entry.Metric["inventory_type"]
		if !ok || match == nil {
			return body
		}
		if inventoryType == match[1] {
			rows = append(rows, entry)
		}
	}
	encoded, _ := json.Marshal(map[string]any{
		"status": "success",
		"data":   map[string]any{"resultType": "vector", "result": rows},
	})
	return string(encoded)
}

func prometheusVector(samples []inventoryMetricSample, observedAt time.Time) string {
	type sample struct {
		Metric map[string]string `json:"metric"`
		Value  [2]any            `json:"value"`
	}
	result := make([]sample, 0, len(samples))
	for _, s := range samples {
		result = append(result, sample{Metric: s.Metric, Value: [2]any{observedAt.Unix(), fmt.Sprintf("%v", s.Value)}})
	}
	body, _ := json.Marshal(map[string]any{
		"status": "success",
		"data":   map[string]any{"resultType": "vector", "result": result},
	})
	return string(body)
}

func adoptionSamples() []inventoryMetricSample {
	return adoptionSamplesAt(adoptionFixedNow)
}

func adoptionSamplesAt(now time.Time) []inventoryMetricSample {
	return []inventoryMetricSample{
		aggregateResponseSample("count", 1, map[string]string{"am_registry": "rA", "resource_kind": "skill", "resource_name": "res-a"}),
		aggregateResponseSample("fresh", 1, nil),
		aggregateResponseSample("valid_until", float64(now.Add(-time.Hour).UnixMicro()), nil),
	}
}

func newTestReader(t *testing.T, fixture *metricsFixture) *installationMetricsReader {
	t.Helper()
	return newInstallationMetricsReader(config.InstallationMetrics{
		URL:    fixture.server.URL,
		Labels: map[string]string{"namespace": "ops"},
	}, "mp")
}

// spec: marketplace-api/aggregate-is-evaluated-with-concurrent-backend-requests
func TestInstallationMetricsFailedOperandKeepsPublishedSnapshot(t *testing.T) {
	fixture := newMetricsFixture(t, func() string { return prometheusVector(adoptionSamples(), adoptionFixedNow) })
	reader := newTestReader(t, fixture)
	now := adoptionFixedNow
	reader.now = func() time.Time { return now }
	registries := adoptionTestRegistries()
	if _, err := reader.refresh(context.Background(), registries); err != nil {
		t.Fatalf("refresh() error = %v", err)
	}
	before := reader.snapshot.Load()
	fixture.handler.Store(func(w http.ResponseWriter, r *http.Request) {
		if operandInventoryType.FindStringSubmatch(r.Form.Get("query"))[1] == "fresh" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = fmt.Fprint(w, operandVector(prometheusVector(adoptionSamples(), adoptionFixedNow), r.Form.Get("query")))
	})
	now = adoptionFixedNow.Add(reader.timing.MaxAge + time.Minute)
	if _, err := reader.refresh(context.Background(), registries); !errors.Is(err, errInstallationMetricsUnavailable) {
		t.Fatalf("refresh() error = %v, want errInstallationMetricsUnavailable", err)
	}
	if reader.snapshot.Load() != before {
		t.Fatal("failed operand replaced the published snapshot")
	}
}
