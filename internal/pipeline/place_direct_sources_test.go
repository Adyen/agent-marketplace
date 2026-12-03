package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
)

func TestWithDirectSourceRootCloses(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := newPlaceGitRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, "nested-registry"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "nested-registry", "manifest.yaml"), []byte("fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	placeFixtureGit(t, repo, "add", ".")
	placeFixtureGit(t, repo, "commit", "-m", "add nested registry")
	origin := mustCanonicalGitURL(t, repo)
	commit, err := lockfile.ParseGitOID("sha1:" + gitCommitForTest(t, repo))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cache.AcquireExactGit(origin, origin, commit); err != nil {
		t.Fatalf("acquire direct source snapshot: %v", err)
	}
	entry := config.RegistryEntry{
		URL: origin, Ref: "main", Path: "nested-registry",
		V4Kind: config.V4SourceGit, Source: config.UserPersonal,
	}
	lock := &lockfile.Document{
		APIVersion: lockfile.APIVersionV2,
		Scope:      lockfile.ScopeUser,
		Registries: []lockfile.GitRegistry{lockfile.NewGitRegistry(origin, entry.Ref, commit)},
	}
	evidence := config.Evidence{}
	evidence.Locks[config.UserPersonal] = lock

	before := directSourceDescriptorCount(t)
	var scoped *fsboundary.Dir
	if err := withDirectSourceRoot(context.Background(), entry, evidence, func(root *fsboundary.Dir) error {
		scoped = root
		_, _, err := root.ReadFile("manifest.yaml", 1024)
		return err
	}); err != nil {
		t.Fatalf("read scoped direct source: %v", err)
	}
	if scoped == nil {
		t.Fatal("direct source callback did not receive a scoped root")
	}
	if after := directSourceDescriptorCount(t); after != before {
		t.Fatalf("open descriptor count after scoped read = %d, want unchanged from %d", after, before)
	}
}

func directSourceDescriptorCount(t *testing.T) int {
	t.Helper()
	directory, err := os.Open("/dev/fd")
	if err != nil {
		t.Fatalf("read open descriptors: %v", err)
	}
	names, readErr := directory.Readdirnames(-1)
	closeErr := directory.Close()
	if readErr != nil || closeErr != nil {
		t.Fatalf("enumerate open descriptors: %v %v", readErr, closeErr)
	}
	return len(names)
}
