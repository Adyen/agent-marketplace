package materialize

import (
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"testing"
)

func makeHookSupportSource(t *testing.T, script string, mode os.FileMode) string {
	t.Helper()
	dir := t.TempDir()
	hooks := filepath.Join(dir, "hooks", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(hooks), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hooks, []byte(`{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"${CLAUDE_PLUGIN_ROOT}/hooks/shared.sh"}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hooks", "shared.sh"), []byte(script), mode); err != nil {
		t.Fatal(err)
	}
	return hooks
}

func resolverHook(t *testing.T, path, name string) resolver.ResolvedArtifact {
	t.Helper()
	root := filepath.Dir(filepath.Dir(path))
	loaded, err := catalog.Load(root, "claude")
	if err != nil || len(loaded.Entries) != 1 || loaded.Entries[0].Kind != ir.KindHook {
		t.Fatalf("Claude support source ingest = %+v / %v", loaded.Entries, err)
	}
	entry := loaded.Entries[0]
	entry.Name = name
	return resolver.ResolvedArtifact{
		Entry:       entry,
		RegistryURL: root,
		CatalogKey:  root,
		V4Kind:      config.V4SourceDirectory,
		Source:      config.RepoCommitted,
		Harnesses:   []hcc.Target{hcc.TargetFactory},
	}
}
