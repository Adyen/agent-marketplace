package telemetry

import (
	"context"
	amconfig "github.com/Adyen/agent-marketplace/internal/config"
	"os"
	"path/filepath"
	"testing"
)

// spec: telemetry/status-and-preview-expose-local-evidence
func TestGetStatusInfoWithQueueAndFailure(t *testing.T) {
	dir := setupTelemetryTest(t)
	stateRoot := filepath.Join(dir, "agent-marketplace", "telemetry")
	queueDir := filepath.Join(stateRoot, "queue", "metrics")
	if err := os.MkdirAll(queueDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(queueDir, "queued.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	diagDir := filepath.Join(stateRoot, "diagnostic")
	if err := os.MkdirAll(diagDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(diagDir, "diag.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	failurePath := filepath.Join(stateRoot, "last-delivery-failure")
	if err := os.WriteFile(failurePath, []byte(`{"time":"2026-08-19T12:00:00Z","error":"network timeout"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	info, err := GetStatusInfo(context.Background())
	if err != nil {
		t.Fatalf("GetStatusInfo: %v", err)
	}
	if info.QueueCount != 1 {
		t.Fatalf("expected queue count 1, got %d", info.QueueCount)
	}
	if info.DiagnosticCount != 1 {
		t.Fatalf("expected diagnostic count 1, got %d", info.DiagnosticCount)
	}
	if info.LastFailure.Error != "network timeout" {
		t.Fatalf("expected network timeout, got %q", info.LastFailure.Error)
	}
}

func setupTelemetryTest(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("AGENT_MARKETPLACE_TELEMETRY_LEVEL", "")
	t.Setenv("AGENT_MARKETPLACE_TELEMETRY_ENDPOINT", "")
	t.Setenv("AGENT_MARKETPLACE_TELEMETRY_COMMUNITY_REPORTING", "")

	orgPath := filepath.Join(dir, "nonexistent-org-config.yaml")
	amconfig.SetTestV3OrganizationConfigPath(t, orgPath)
	return dir
}
