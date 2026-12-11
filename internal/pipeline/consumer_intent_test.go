package pipeline

import (
	"context"
	"errors"
	"github.com/Adyen/agent-marketplace/internal/config"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
