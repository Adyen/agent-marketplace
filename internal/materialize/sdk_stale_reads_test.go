package materialize

import (
	"context"
	"errors"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

type sdkStaleReadObserver struct {
	slog.Handler
	mutate func(string, string)
}

func (h sdkStaleReadObserver) Handle(ctx context.Context, record slog.Record) error {
	phase, path := "", ""
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key == "phase" {
			phase = attr.Value.String()
		}
		if attr.Key == "path" {
			path = attr.Value.String()
		}
		return true
	})
	h.mutate(phase, path)
	return h.Handler.Handle(ctx, record)
}

// spec: materialization/sdk-stale-reads-refuse-multiply-linked-payloads
func TestSDKStaleReadsRefuseMultiplyLinkedPayloads(t *testing.T) {
	output, foreignRoot := t.TempDir(), t.TempDir()
	stale, foreign := filepath.Join(output, "stale.txt"), filepath.Join(foreignRoot, "foreign.txt")
	if err := os.WriteFile(stale, []byte("independently authored inert stale payload"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(stale, foreign); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(foreign)
	if err != nil {
		t.Fatal(err)
	}
	report, err := hcc.Materialize(&hcc.Result{}, output, hcc.WithWriteMode(hcc.WriteModeSync), hcc.WithPruneStale(true))
	if after, statErr := os.Stat(stale); statErr != nil || !os.SameFile(before, after) {
		t.Fatalf("SDK deleted multiply-linked stale payload: report=%+v err=%v stat=%v", report, err, statErr)
	}
	if !errors.Is(err, fsboundary.ErrUnsafeFile) {
		t.Fatalf("SDK stale reader did not refuse unsafe file: %+v %v", report, err)
	}
	if raw, err := os.ReadFile(foreign); err != nil || string(raw) != "independently authored inert stale payload" {
		t.Fatalf("foreign bytes changed: %q %v", raw, err)
	}
	if after, err := os.Stat(foreign); err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("foreign metadata changed: %v", err)
	}
	if entries, err := os.ReadDir(output); err != nil || len(entries) != 1 || entries[0].Name() != "stale.txt" {
		t.Fatalf("refusal changed output membership: %v %v", entries, err)
	}
	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	report, err = hcc.Materialize(&hcc.Result{}, output, hcc.WithWriteMode(hcc.WriteModeSync), hcc.WithPruneStale(true))
	if err != nil || len(report.StaleCandidates) != 1 || report.StaleCandidates[0].Path != "stale.txt" {
		t.Fatalf("healthy regular stale prune failed: %+v %v", report, err)
	}
	if entries, err := os.ReadDir(output); err != nil || len(entries) != 0 {
		t.Fatalf("healthy SDK did not remove actual stale payload/stage: %v %v", entries, err)
	}
}
