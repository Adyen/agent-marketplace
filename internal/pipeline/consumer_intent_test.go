package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

func mutateIncludeSkill(m *LayerMutation) error {
	binding, err := m.EnsureRegistry(config.RegistryEntry{URL: "https://example.com/registry.git", Ref: "main"})
	if err != nil {
		return err
	}
	return m.Apply(binding, config.SelectionChange{Operation: config.SelectionInclude, Locators: []config.ResourceLocator{{Kind: ir.KindSkill, Name: "one"}}})
}

// spec: config-mutation/unrelated-edit-leaves-an-empty-harnesses-list-as-written
func TestInstallSelectionPreservesEmptyHarnessesList(t *testing.T) {
	home := isolateConsumerPipeline(t)
	userPath := filepath.Join(home, ".agents", "config.yaml")
	writeFileMode(t, userPath, "apiVersion: agent-marketplace/v4\nharnesses: []\n", 0o600)

	if err := EditLayerAtPath(config.LayerTarget{Source: config.UserPersonal, StagedPath: userPath, DeclaringPath: userPath}, mutateIncludeSkill); err != nil {
		t.Fatalf("install selection edit: %v", err)
	}
	after, err := os.ReadFile(userPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(after), "harnesses: []") || strings.Contains(string(after), "targets:") {
		t.Fatalf("install selection changed the empty harnesses spelling:\n%s", after)
	}
	if !strings.Contains(string(after), "skill/one") {
		t.Fatalf("install selection was not written:\n%s", after)
	}
}

func isolateConsumerPipeline(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".state"))
	config.SetTestOrganizationConfigPath(t, filepath.Join(home, "missing-org.yaml"))
	return home
}

func assertConsumerFormatError(t *testing.T, err error, code, path string) {
	t.Helper()
	var diagnostic *config.V4ValidationError
	if !errors.As(err, &diagnostic) || diagnostic.Code != code || diagnostic.Path != path || !strings.Contains(diagnostic.Msg, "apiVersion") {
		t.Fatalf("error = %v, want %s at %s apiVersion", err, code, path)
	}
}

// spec: consumer-config-format/mutations-refuse-before-new-writes-or-prunes
func TestStagedMutationRevalidatesFormatBeforeReconcile(t *testing.T) {
	isolateConsumerPipeline(t)
	t.Setenv("TMPDIR", t.TempDir())
	repo := canonicalTempDir(t)
	path := config.ProjectConfigPath(repo)
	original := "apiVersion: agent-marketplace/v4\n"
	writeFileMode(t, path, original, 0o600)
	called := false
	err := MutateConfigWithDependencies(context.Background(), repo, repo, func(mapper ConfigPathMapper) error {
		shadow, err := mapper(path)
		if err != nil {
			return err
		}
		return os.WriteFile(shadow, []byte("apiVersion: agent-marketplace/v2\n"), 0o600)
	}, func(context.Context, string, string, bool, []StagedConfigEdit) (DependencyLockView, error) {
		called = true
		return DependencyLockView{}, nil
	})
	assertConsumerFormatError(t, err, "v4.api-version", path)
	if data, err := os.ReadFile(path); err != nil || string(data) != original || called {
		t.Fatalf("invalid staged output escaped: %q, %v, reconcile=%t", data, err, called)
	}
	assertNoStagingResidue(t)
	// A supported candidate actually reaches the same publication callback.
	candidate := "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n"
	err = MutateConfigWithDependencies(context.Background(), repo, repo, func(mapper ConfigPathMapper) error {
		shadow, err := mapper(path)
		if err != nil {
			return err
		}
		return os.WriteFile(shadow, []byte(candidate), 0o600)
	}, commitStagedEdits(filepath.Join(repo, "state")))
	if data, readErr := os.ReadFile(path); err != nil || readErr != nil || string(data) != candidate {
		t.Fatalf("supported staged publication control: %q, %v, %v", data, err, readErr)
	}
	assertNoStagingResidue(t)
}
