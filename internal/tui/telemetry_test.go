package tui

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"errors"
	amconfig "github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/telemetry"
	tmcfg "github.com/Adyen/agent-marketplace/internal/telemetry/config"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	metricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	tracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracev1pb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type testSpanExporter struct {
	mu                 sync.Mutex
	spans              []*tracev1pb.Span
	inventoryHarnesses []string
	server             *httptest.Server
}

func newTestSpanExporter(t *testing.T) *testSpanExporter {
	t.Helper()
	e := &testSpanExporter{}
	e.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/metrics" {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read metrics: %v", err)
			} else {
				var req metricspb.ExportMetricsServiceRequest
				if err := proto.Unmarshal(body, &req); err != nil {
					t.Errorf("unmarshal metrics: %v", err)
				} else {
					e.mu.Lock()
					for _, resource := range req.ResourceMetrics {
						for _, scope := range resource.ScopeMetrics {
							for _, metric := range scope.Metrics {
								if metric.Name == string(tmcfg.InventorySnapshotName) {
									for _, point := range metric.GetGauge().GetDataPoints() {
										e.inventoryHarnesses = append(e.inventoryHarnesses, attrValue(point.Attributes, "harnesses"))
									}
								}
							}
						}
					}
					e.mu.Unlock()
				}
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.URL.Path != "/v1/traces" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
			w.WriteHeader(http.StatusOK)
			return
		}
		var req tracepb.ExportTraceServiceRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			t.Errorf("unmarshal traces: %v", err)
			w.WriteHeader(http.StatusOK)
			return
		}
		e.mu.Lock()
		for _, rs := range req.ResourceSpans {
			for _, ils := range rs.ScopeSpans {
				e.spans = append(e.spans, ils.Spans...)
			}
		}
		e.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(e.server.Close)
	return e
}

func (e *testSpanExporter) findSpan(name string) *tracev1pb.Span {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range e.spans {
		if s.Name == name {
			return s
		}
	}
	return nil
}

func (e *testSpanExporter) spansNamed(name string) []*tracev1pb.Span {
	e.mu.Lock()
	defer e.mu.Unlock()
	var spans []*tracev1pb.Span
	for _, s := range e.spans {
		if s.Name == name {
			spans = append(spans, s)
		}
	}
	return spans
}

// inventorySnapshotHarnesses returns the harnesses attribute of each exported
// inventory snapshot, in export order.
func (e *testSpanExporter) inventorySnapshotHarnesses() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.inventoryHarnesses...)
}

func (e *testSpanExporter) waitForSpan(name string, timeout time.Duration) *tracev1pb.Span {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if span := e.findSpan(name); span != nil {
			return span
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

func attrValue(attrs []*commonpb.KeyValue, key string) string {
	for _, a := range attrs {
		if a.Key == key && a.Value != nil {
			return a.Value.GetStringValue()
		}
	}
	return ""
}

func setupTuiTelemetry(t *testing.T, e *testSpanExporter) (context.Context, *telemetry.Telemetry) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	user := amconfig.Settings{
		Telemetry: &tmcfg.TelemetryConfig{
			Level:    tmcfg.LevelDetailed,
			Endpoint: e.server.URL,
		},
	}

	state, err := telemetry.ResolveTelemetryConfig(amconfig.Settings{}, user, "", "")
	if err != nil {
		t.Fatalf("resolve telemetry config: %v", err)
	}

	tel, err := telemetry.New(context.Background(), state, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("new telemetry: %v", err)
	}

	ctx := telemetry.NewContext(context.Background(), tel, "tui", time.Now(), "factory", false, telemetry.Span{}, false)
	return ctx, tel
}

func snapshotForHarness(target hcc.Target) *pipeline.ResolveResult {
	return &pipeline.ResolveResult{
		MergedCfg:           &amconfig.Config{},
		TargetHarnesses:     []hcc.Target{target},
		TargetHarnessSource: amconfig.UserPersonal,
	}
}

func applyFinalSnapshot(m Model, generation requestGeneration, result *pipeline.ResolveResult) Model {
	updated, _ := m.Update(snapshotLoadedMsg{generation: generation, mergedCfg: result.MergedCfg, inventoryResult: result})
	return updated.(Model)
}

// spec: telemetry/failed-final-snapshot-records-nothing
func TestModelFlushRecordsNothingAfterFailedFinalSnapshot(t *testing.T) {
	e := newTestSpanExporter(t)
	ctx, tel := setupTuiTelemetry(t, e)
	m := NewModel(t.TempDir(), t.TempDir())
	m.ctx = ctx
	m = applyFinalSnapshot(m, m.beginRequest(requestSnapshot), snapshotForHarness(hcc.TargetFactory))
	failed := snapshotForHarness(hcc.TargetCursor)
	failed.Errors = []error{errors.New("resolution failed")}
	m = applyFinalSnapshot(m, m.beginRequest(requestSnapshot), failed)
	m.pendingInventory.flush(ctx)
	if err := tel.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if got := e.inventorySnapshotHarnesses(); len(got) != 0 {
		t.Fatalf("failed final snapshot recorded inventory: %v", got)
	}
}

// inventoryExitProbe stands in for the startup load: Init delivers scripted
// accepted final snapshots, checks that session work records nothing, then quits.
type inventoryExitProbe struct {
	Model
	snapshots []*pipeline.ResolveResult
}

type scriptedSnapshotMsg struct{ result *pipeline.ResolveResult }

func (p inventoryExitProbe) Init() tea.Cmd {
	var cmds []tea.Cmd
	for _, result := range p.snapshots {
		cmds = append(cmds, func() tea.Msg { return scriptedSnapshotMsg{result: result} })
	}
	pipeline.RecordResolvedInventory(p.ctx, *snapshotForHarness(hcc.TargetClaude))
	return tea.Sequence(append(cmds, tea.Quit)...)
}

func (p inventoryExitProbe) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if scripted, ok := msg.(scriptedSnapshotMsg); ok {
		msg = snapshotLoadedMsg{generation: p.beginRequest(requestSnapshot), mergedCfg: scripted.result.MergedCfg, inventoryResult: scripted.result}
	}
	next, cmd := p.Model.Update(msg)
	p.Model = next.(Model)
	return p, cmd
}

// spec: telemetry/interactive-edits-record-only-the-final-configuration
// spec: telemetry/session-operations-do-not-record-inventory
func TestRunRecordsFinalInventoryOnExit(t *testing.T) {
	e := newTestSpanExporter(t)
	ctx, tel := setupTuiTelemetry(t, e)
	snapshots := []*pipeline.ResolveResult{snapshotForHarness(hcc.TargetFactory), snapshotForHarness(hcc.TargetCursor)}
	err := runSession(ctx, t.TempDir(), t.TempDir(), func(model tea.Model) error {
		return runTUIModel(inventoryExitProbe{Model: model.(Model), snapshots: snapshots}, tea.WithInput(nil), tea.WithOutput(io.Discard))
	})
	if err != nil {
		t.Fatalf("run session: %v", err)
	}
	if err := tel.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if got := e.inventorySnapshotHarnesses(); len(got) != 1 || got[0] != "cursor" {
		t.Fatalf("inventory harnesses = %v, want one snapshot for the last accepted configuration [cursor]", got)
	}
}
