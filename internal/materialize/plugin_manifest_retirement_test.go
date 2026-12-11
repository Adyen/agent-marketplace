package materialize

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"testing"
)

func claudeSkillEntry(name string) resolver.ResolvedArtifact {
	skill := ir.NewSkill(name, "A skill", "Body", nil, nil, ir.SourceRef{})
	return resolver.ResolvedArtifact{
		Entry:     catalog.Entry{Kind: ir.KindSkill, Name: name, Path: filepath.Join("skills", name, "SKILL.md"), Resource: skill},
		Source:    config.RepoCommitted,
		Harnesses: []hcc.Target{hcc.TargetClaude},
	}
}

func claudeSubagentEntry(name string) resolver.ResolvedArtifact {
	subagent := ir.NewSubagent(name, "A droid", "You are a worker", "claude-sonnet-4-5-20250929", []string{"Read"}, "", nil, "", nil, ir.SourceRef{})
	return resolver.ResolvedArtifact{
		Entry:     catalog.Entry{Kind: ir.KindSubagent, Name: name, Path: filepath.Join("agents", name+".md"), Resource: subagent},
		Source:    config.RepoCommitted,
		Harnesses: []hcc.Target{hcc.TargetClaude},
	}
}

// spec: materialization/sync-writes-no-claude-plugin-manifest
func TestSyncWritesNoClaudePluginManifest(t *testing.T) {
	repoRoot := t.TempDir()
	t.Setenv("HOME", t.TempDir())

	resolved := []resolver.ResolvedArtifact{
		claudeSkillEntry("my-skill"),
		claudeSubagentEntry("my-agent"),
	}
	if _, err := Run(context.Background(), repoRoot, resolved); err != nil {
		t.Fatalf("Run: %v", err)
	}
	manifest := filepath.Join(repoRoot, ".claude", ".claude-plugin", "plugin.json")
	if _, err := os.Lstat(manifest); !os.IsNotExist(err) {
		t.Fatalf("expected no plugin manifest, found %s", manifest)
	}
	if _, err := os.Stat(filepath.Join(repoRoot, ".claude", "skills", "my-skill", "SKILL.md")); err != nil {
		t.Fatalf("expected materialized skill: %v", err)
	}
}

// spec: materialization/sync-retires-earlier-managed-manifest-entries
func TestSyncDeletesManifestWhenOnlyEmptiesRemain(t *testing.T) {
	repoRoot := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	pluginDir := filepath.Join(repoRoot, ".claude", ".claude-plugin")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(pluginDir, "plugin.json")
	if err := os.WriteFile(manifestPath, []byte(`{
  "skills": [
    {"name": "managed-skill", "_managed_by": "agent-marketplace"}
  ],
  "agents": []
}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Run(context.Background(), repoRoot, []resolver.ResolvedArtifact{claudeSkillEntry("installed-skill")}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, err := os.Lstat(manifestPath); !os.IsNotExist(err) {
		t.Fatalf("expected manifest deleted, got err=%v", err)
	}
	if _, err := os.Lstat(pluginDir); !os.IsNotExist(err) {
		t.Fatalf("expected .claude-plugin directory removed, got err=%v", err)
	}
}

// spec: materialization/check-reports-pending-manifest-retirement-without-writing
func TestSyncCheckReportsManifestRetirementDrift(t *testing.T) {
	writeManifest := func(t *testing.T, repoRoot, body string) string {
		t.Helper()
		pluginDir := filepath.Join(repoRoot, ".claude", ".claude-plugin")
		if err := os.MkdirAll(pluginDir, 0o755); err != nil {
			t.Fatal(err)
		}
		manifestPath := filepath.Join(pluginDir, "plugin.json")
		if err := os.WriteFile(manifestPath, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return manifestPath
	}

	t.Run("pending retirement is the only drift", func(t *testing.T) {
		repoRoot := t.TempDir()
		t.Setenv("HOME", t.TempDir())
		resolved := []resolver.ResolvedArtifact{claudeSkillEntry("installed-skill")}
		if _, err := Run(context.Background(), repoRoot, resolved); err != nil {
			t.Fatalf("Run: %v", err)
		}
		original := `{
  "skills": [
    {"name": "managed-skill", "_managed_by": "agent-marketplace"}
  ]
}`
		manifestPath := writeManifest(t, repoRoot, original)

		report, err := Run(context.Background(), repoRoot, resolved, WithDryRun())
		if err != nil {
			t.Fatalf("Run dry-run: %v", err)
		}
		if report == nil || report.InSync() {
			t.Fatal("expected dry-run to report drift for the pending manifest retirement")
		}
		content, err := os.ReadFile(manifestPath)
		if err != nil {
			t.Fatalf("read manifest: %v", err)
		}
		if string(content) != original {
			t.Fatalf("dry-run modified the manifest: %s", content)
		}
	})

	t.Run("manifest without managed entries stays in sync", func(t *testing.T) {
		repoRoot := t.TempDir()
		t.Setenv("HOME", t.TempDir())
		resolved := []resolver.ResolvedArtifact{claudeSkillEntry("installed-skill")}
		if _, err := Run(context.Background(), repoRoot, resolved); err != nil {
			t.Fatalf("Run: %v", err)
		}
		original := `{
  "skills": [
    {"name": "user-skill", "description": "keep me"}
  ],
  "name": "user-plugin"
}`
		manifestPath := writeManifest(t, repoRoot, original)

		report, err := Run(context.Background(), repoRoot, resolved, WithDryRun())
		if err != nil {
			t.Fatalf("Run dry-run: %v", err)
		}
		if report == nil || !report.InSync() {
			t.Fatal("expected dry-run in sync for a manifest without managed entries")
		}
		content, err := os.ReadFile(manifestPath)
		if err != nil {
			t.Fatalf("read manifest: %v", err)
		}
		if string(content) != original {
			t.Fatalf("dry-run modified the manifest: %s", content)
		}
	})
}

// spec: materialization/factory-plugin-directory-is-left-alone
func TestFactoryPluginDirectoryLeftAlone(t *testing.T) {
	repoRoot := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	pluginDir := filepath.Join(repoRoot, ".factory", ".factory-plugin")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(pluginDir, "plugin.json")
	original := `{
  "droids": [
    {"name": "stale", "description": "old", "_managed_by": "agent-marketplace"}
  ],
  "name": "user-plugin"
}`
	if err := os.WriteFile(manifestPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	subagent := ir.NewSubagent("worker-generic", "Worker", "You are a worker", "claude-sonnet-4-5-20250929", []string{"Read"}, "", nil, "", nil, ir.SourceRef{})
	resolved := []resolver.ResolvedArtifact{
		{
			Entry:     catalog.Entry{Kind: ir.KindSubagent, Name: "worker-generic", Path: filepath.Join(t.TempDir(), "worker-generic.md"), Resource: subagent},
			Source:    config.RepoCommitted,
			Harnesses: []hcc.Target{hcc.TargetFactory},
		},
	}
	if _, err := Run(context.Background(), repoRoot, resolved); err != nil {
		t.Fatalf("Run: %v", err)
	}
	content, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("expected .factory-plugin/plugin.json left in place: %v", err)
	}
	if string(content) != original {
		t.Fatalf("sync modified the retired .factory-plugin directory: %s", content)
	}
}
