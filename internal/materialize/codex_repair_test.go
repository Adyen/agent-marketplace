package materialize

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	targetmeta "github.com/Adyen/agent-marketplace/pkg/harness-compilation/target"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func codexRepairResolved(name string, resource ir.Resource, source config.Source) resolver.ResolvedArtifact {
	return resolver.ResolvedArtifact{
		Entry:     catalog.Entry{Name: name, Resource: resource},
		Source:    source,
		Harnesses: []targetmeta.Target{targetmeta.TargetCodex},
	}
}

func codexRepairDuplicateDiag(t *testing.T, preview *RepairPreview, key string, resources ...string) {
	t.Helper()
	for _, d := range preview.Diags {
		if d.Code != diag.CodeMaterializeCodexDuplicateIdentity || !strings.Contains(d.Message, strconv.Quote(key)) {
			continue
		}
		if d.Severity != diag.SeverityError {
			t.Fatalf("duplicate identity %q is not an error: %+v", key, d)
		}
		for _, resource := range resources {
			if !strings.Contains(d.Message, strconv.Quote(resource)) {
				t.Fatalf("duplicate identity %q does not name %q: %+v", key, resource, d)
			}
		}
		return
	}
	t.Fatalf("duplicate desired identity %q not refused like sync: %+v", key, preview.Diags)
}

// spec: owned-entry-reconciliation/duplicate-desired-codex-mcp-identity-is-refused-by-repair
func TestCodexRepairPreviewRefusesDuplicateDesiredMCPIdentityWithoutConfig(t *testing.T) {
	repoRoot := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	selection := []resolver.ResolvedArtifact{
		codexRepairResolved("alpha", ir.NewMcpServer("shared", "alpha-binary", nil, nil, nil, ir.SourceRef{}), config.RepoCommitted),
		codexRepairResolved("beta", ir.NewMcpServer("shared", "beta-binary", nil, nil, nil, ir.SourceRef{}), config.RepoCommitted),
	}
	preview, err := CodexRepairPreview(context.Background(), repoRoot, selection)
	if err != nil {
		t.Fatal(err)
	}
	codexRepairDuplicateDiag(t, preview, "shared", "alpha", "beta")
	if _, err := os.Lstat(filepath.Join(repoRoot, ".codex", codexMCPFile)); !os.IsNotExist(err) {
		t.Fatalf("preview created config.toml: %v", err)
	}
}
