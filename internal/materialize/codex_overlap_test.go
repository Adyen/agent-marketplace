package materialize

import (
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	targetmeta "github.com/Adyen/agent-marketplace/pkg/harness-compilation/target"
	"os"
	"path/filepath"
	"testing"
)

func codexSubagent(name, prompt string, source config.Source) resolver.ResolvedArtifact {
	resource := ir.NewSubagent(name, "Review", prompt, "gpt-5.6-terra", nil, "high", nil, "", nil, ir.SourceRef{})
	return codexResource(name, resource, source)
}

func codexResource(name string, resource ir.Resource, source config.Source) resolver.ResolvedArtifact {
	return resolver.ResolvedArtifact{
		Entry:     catalog.Entry{Name: name, Resource: resource},
		Source:    source,
		Harnesses: []targetmeta.Target{targetmeta.TargetCodex},
	}
}

func codexSkill(t *testing.T, name string, source config.Source) resolver.ResolvedArtifact {
	t.Helper()
	sourceDir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte("---\nname: " + name + "\ndescription: Test skill\n---\n\nBody\n")
	if err := os.WriteFile(filepath.Join(sourceDir, "SKILL.md"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	resource := ir.NewSkill(name, "Test skill", "Body\n", nil, nil, ir.SourceRef{})
	return resolver.ResolvedArtifact{
		Entry:     catalog.Entry{Name: name, Path: sourceDir, Resource: resource},
		Source:    source,
		Harnesses: []targetmeta.Target{targetmeta.TargetCodex},
	}
}
