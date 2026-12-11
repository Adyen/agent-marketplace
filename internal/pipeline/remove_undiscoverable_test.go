package pipeline

import (
	"context"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spec: resource-removal/ambiguous-undiscoverable-selections-require-disambiguation
func TestRemoveUndiscoverableKindAmbiguity(t *testing.T) {
	isolateConsumerPipeline(t)
	repo, source := t.TempDir(), t.TempDir()
	t.Chdir(repo)
	writeFile(t, filepath.Join(source, "commands", "shared.md"), "---\ndescription: Live command\n---\nCommand body\n")
	path := config.ProjectConfigPath(repo)
	initial := fmt.Sprintf("apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources:\n  team: {directory: %q, source_harness: factory}\nresources:\n  team: [skill/shared, command/shared]\n", source)
	writeFile(t, path, initial)
	if _, err := Remove(context.Background(), RemoveOptions{RepoRoot: repo, ResourceName: "shared", Scope: ScopeRepo}); err == nil || !strings.Contains(err.Error(), "--kind") {
		t.Fatalf("expected kind disambiguation, got %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != initial {
		t.Fatalf("ambiguous removal changed config: %v\n%s", err, data)
	}
	if _, err := Remove(context.Background(), RemoveOptions{RepoRoot: repo, ResourceName: "shared", Scope: ScopeRepo, Kind: ir.KindSkill, HasKind: true}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "skill/shared") || !strings.Contains(string(data), "command/shared") {
		t.Fatalf("kind disambiguation edited wrong selection: %v\n%s", err, data)
	}
}

// spec: resource-removal/undiscoverable-removal-respects-scope-and-required-policy
func TestRemoveUndiscoverableIncludedSelection(t *testing.T) {
	isolateConsumerPipeline(t)
	repo, source := t.TempDir(), t.TempDir()
	t.Chdir(repo)
	writeSkill(t, source, "keep", "Keep selected", nil)
	root := config.ProjectConfigPath(repo)
	include := filepath.Join(filepath.Dir(root), "team.yaml")
	body := fmt.Sprintf("sources:\n  team: {directory: %q, source_harness: factory}\nresources:\n  team: [skill/gone, skill/keep]\n", source)
	writeFile(t, include, body)
	writeFile(t, root, "apiVersion: agent-marketplace/v4\nharnesses: [factory]\ninclude: team.yaml\n")
	if _, err := Remove(context.Background(), RemoveOptions{RepoRoot: repo, ResourceName: "gone", Scope: ScopeRepo}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(include)
	if err != nil || string(after) != body {
		t.Fatalf("included file changed: %v\n%s", err, after)
	}
	result := Resolve(context.Background(), ResolveOptions{Workspace: mustWorkspace(t, repo), SkipInventory: true})
	if len(result.Errors) != 0 || len(result.ResolveErrors) != 0 || len(result.Resolved) != 1 || result.Resolved[0].Name != "keep" {
		t.Fatalf("included selection not suppressed: %v, %v, %#v", result.Errors, result.ResolveErrors, result.Resolved)
	}
}
