package e2e_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// capturedRequest records a single OTLP/HTTP request seen by the test server.
type capturedRequest struct {
	method string
	path   string
	body   []byte
}

// telemetryServer is a test HTTP server that records OTLP/HTTP requests and
// can be configured to fail the first N requests.
type telemetryServer struct {
	*httptest.Server

	mu         sync.Mutex
	requests   []capturedRequest
	count      atomic.Int32
	failFirstN atomic.Int32
}

func newTelemetryServer(t *testing.T) *telemetryServer {
	ts := &telemetryServer{}
	ts.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()

		ts.mu.Lock()
		ts.requests = append(ts.requests, capturedRequest{
			method: r.Method,
			path:   r.URL.Path,
			body:   body,
		})
		ts.mu.Unlock()

		idx := ts.count.Add(1) - 1
		if idx < ts.failFirstN.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("server error"))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func (ts *telemetryServer) setFailFirstN(n int32) {
	ts.failFirstN.Store(n)
}

// telemetryEnv creates a sandbox with a minimal global config so non-catalog
// commands like list run without interactive prompts.
func telemetryEnv(t *testing.T, srv *telemetryServer) *Env {
	env := newEnv(t)
	env.WriteGlobalConfig(`
harnesses:
  - factory
`)
	env.InitGitRepo()
	return env
}

// TestTelemetryPurge verifies that telemetry purge removes queued records and
// retained diagnostic payloads.
func TestTelemetryPurge(t *testing.T) {
	t.Parallel()
	srv := newTelemetryServer(t)
	env := telemetryEnv(t, srv)

	srv.setFailFirstN(1)
	r := env.RunAMWithEnv(map[string]string{
		"AGENT_MARKETPLACE_TELEMETRY_LEVEL":    "basic",
		"AGENT_MARKETPLACE_TELEMETRY_ENDPOINT": srv.URL,
	}, "list")
	if r.ExitCode != 0 {
		t.Fatalf("list should exit 0, got %d:\n%s", r.ExitCode, r.Combined)
	}

	status := env.RunAM("telemetry", "status")
	if !strings.Contains(status.Combined, "Pending records:       1") {
		t.Fatalf("expected one pending queued record, got:\n%s", status.Combined)
	}

	purge := env.RunAM("telemetry", "purge")
	if purge.ExitCode != 0 {
		t.Fatalf("telemetry purge should exit 0, got %d:\n%s", purge.ExitCode, purge.Combined)
	}
	if !strings.Contains(purge.Combined, "Purged 1 queued record") {
		t.Fatalf("expected purge to remove 1 queued record, got:\n%s", purge.Combined)
	}

	status = env.RunAM("telemetry", "status")
	if !strings.Contains(status.Combined, "Pending records:       0") {
		t.Fatalf("expected zero pending queued records after purge, got:\n%s", status.Combined)
	}
}

func TestTelemetryDiagnosticNoninteractiveRetainsPayload(t *testing.T) {
	t.Parallel()
	srv := newTelemetryServer(t)
	env := telemetryEnv(t, srv)

	r := env.RunAMWithEnv(map[string]string{
		"AGENT_MARKETPLACE_TELEMETRY_LEVEL":    "detailed",
		"AGENT_MARKETPLACE_TELEMETRY_ENDPOINT": srv.URL,
	}, "--diagnostic", "list")
	if r.ExitCode != 0 {
		t.Fatalf("diagnostic list should exit 0, got %d:\n%s", r.ExitCode, r.Combined)
	}
	if !strings.Contains(r.Combined, "requires interactive acknowledgement at a terminal") || !strings.Contains(r.Combined, "The payload has been retained at") {
		t.Fatalf("expected interactive acknowledgement & retained payload messages, got:\n%s", r.Combined)
	}
	srv.mu.Lock()
	n := len(srv.requests)
	srv.mu.Unlock()
	if n != 0 {
		t.Fatalf("noninteractive diagnostic must send no requests, got %d:\n%s", n, r.Combined)
	}
}
