package materialize

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/harness"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dropOwnershipState deletes the durable record for a target root, which is how
// a real user reaches the repair surface: "Missing or corrupt ownership state
// makes all existing aggregate entries unmanaged". Everything sync wrote is then
// present on disk but unproven, which is exactly the state `doctor --repair`
// exists to recover from.
func dropOwnershipState(t *testing.T, outDir string) {
	t.Helper()
	store, err := ownership.Open(outDir)
	if err != nil {
		t.Fatalf("open ownership store: %v", err)
	}
	if err := os.Remove(store.StateFile()); err != nil {
		t.Fatalf("remove ownership state: %v", err)
	}
}

func devinMcpSelection(names ...string) []resolver.ResolvedArtifact {
	resolved := make([]resolver.ResolvedArtifact, 0, len(names))
	for _, name := range names {
		resolved = append(resolved, devinResolvedResource(name, ir.NewMcpServer(name, name+"-binary", nil, nil, nil, ir.SourceRef{}), false))
	}
	return resolved
}

func repairFileFor(t *testing.T, preview *RepairPreview, rel string) *RepairFile {
	t.Helper()
	for _, file := range preview.Files {
		if file.Rel == rel {
			return file
		}
	}
	t.Fatalf("preview has no repair file for %q (%d files)", rel, len(preview.Files))
	return nil
}

// TestDevinRepairAdoptionRecordsOwnershipWithoutChangingBytes pins "`doctor
// --repair --yes` adopts exact current desired matches": adoption is a statement
// about the RECORD, so the user's file must come out byte-for-byte identical.
// spec: owned-entry-reconciliation/identical-values-are-offered-for-adoption
func TestDevinRepairAdoptionRecordsOwnershipWithoutChangingBytes(t *testing.T) {
	repoRoot, _ := devinEnv(t)
	root := devinProjectRoot(repoRoot)
	selection := devinMcpSelection("managed")
	if _, err := Run(context.Background(), repoRoot, selection); err != nil {
		t.Fatalf("sync run: %v", err)
	}
	mcpPath := filepath.Join(root, harness.DevinMcpConfigFile)
	dropOwnershipState(t, root)
	before := readFileString(t, mcpPath)

	preview, err := DevinRepairPreview(context.Background(), repoRoot, selection)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	file := repairFileFor(t, preview, harness.DevinMcpConfigFile)
	result, err := file.Adopt([]int{0})
	if err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if result.Generation == 0 {
		t.Fatal("adoption did not commit an ownership generation")
	}
	if result.BackupPath == "" {
		t.Fatal("adoption did not take a safety backup")
	}
	if got := readFileString(t, mcpPath); got != before {
		t.Fatalf("adoption changed the aggregate bytes:\nbefore:\n%s\nafter:\n%s", before, got)
	}

	after, err := DevinRepairPreview(context.Background(), repoRoot, selection)
	if err != nil {
		t.Fatalf("second preview: %v", err)
	}
	if after.Actionable() {
		t.Fatal("the adopted entry is still nominated; adoption did not record ownership")
	}

	// A proven owned entry is now prunable, which is the whole point of
	// adopting it: deselecting the resource removes it.
	if _, err := Run(context.Background(), repoRoot, nil); err != nil {
		t.Fatalf("prune run: %v", err)
	}
	if got := readFileString(t, mcpPath); strings.Contains(got, "managed-binary") {
		t.Fatalf("adopted entry did not become prunable:\n%s", got)
	}
}
