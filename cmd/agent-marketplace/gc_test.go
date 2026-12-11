package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestGcCommandDryRunReportsOrphanedCacheDirectoriesWithoutDeleting(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  security: {git: ssh://git@example.com/security.git, ref: main}
`)
	writeFile(t, filepath.Join(homeDir, ".agents", "lock.yaml"), "apiVersion: agent-marketplace-lock/v1\nscope: user\n")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  hosted: {git: ssh://git@example.com/repo-skills.git, ref: main}
`)
	writeFile(t, filepath.Join(repoRoot, ".agents", "lock.yaml"), "apiVersion: agent-marketplace-lock/v1\nscope: repo\n")

	activeRepoCache := filepath.Join(cache.CacheDir(), cache.HashURL("ssh://git@example.com/repo-skills.git"))
	activeGlobalCache := filepath.Join(cache.CacheDir(), cache.HashURL("ssh://git@example.com/security.git"))
	orphanCache := filepath.Join(cache.CacheDir(), cache.HashURL("https://git.example.com/legacy-skills.git"))

	writeFile(t, filepath.Join(activeRepoCache, "main", ".gitkeep"), "active\n")
	writeFile(t, filepath.Join(activeRepoCache, "v1.0.0", ".gitkeep"), "keep stale ref for active registry\n")
	writeFile(t, filepath.Join(activeGlobalCache, "main", ".gitkeep"), "global\n")
	writeFile(t, filepath.Join(orphanCache, "main", ".gitkeep"), "orphan\n")

	withWorkingDir(t, repoRoot)

	output, err := executeCommand("gc", "--dry-run")
	if err != nil {
		t.Fatalf("expected gc dry-run to succeed: %v\n%s", err, output)
	}

	if !strings.Contains(output, orphanCache) {
		t.Fatalf("expected dry-run output to mention orphan cache %q, got:\n%s", orphanCache, output)
	}

	if strings.Contains(output, activeRepoCache) || strings.Contains(output, activeGlobalCache) {
		t.Fatalf("expected dry-run output to skip active cache directories, got:\n%s", output)
	}

	if _, err := os.Stat(orphanCache); err != nil {
		t.Fatalf("expected dry-run to leave orphan cache on disk: %v", err)
	}

	if _, err := os.Stat(filepath.Join(activeRepoCache, "v1.0.0")); err != nil {
		t.Fatalf("expected active registry cache refs to stay on disk: %v", err)
	}

	if !strings.Contains(output, "Would remove 1 cache entries") {
		t.Fatalf("expected dry-run summary in output, got:\n%s", output)
	}
}

type gcPreflightPolicyInjector struct {
	path     string
	contents []byte
	mutated  atomic.Bool
	failed   error
}

func (w *gcPreflightPolicyInjector) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("marketplace cache garbage collection completed")) && bytes.Contains(p, []byte("dry_run=true")) && w.mutated.CompareAndSwap(false, true) {
		w.failed = os.WriteFile(w.path, w.contents, 0o600)
	}
	return len(p), nil
}

// spec: cache-garbage-collection/organization-acquisition-lock-appears-after-preflight
func TestGcCommandRefusesOrganizationLockAppearingAfterPreflight(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	testGcCommandRefusesPolicyChangeAfterPreflight(t, false)
}

// spec: cache-garbage-collection/configuration-changes-after-preflight
func TestGcCommandRefusesConfigChangeAfterPreflight(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	testGcCommandRefusesPolicyChangeAfterPreflight(t, true)
}

func testGcCommandRefusesPolicyChangeAfterPreflight(t *testing.T, configChange bool) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	var activeDigest string
	var requests atomic.Int32
	server := newV4MarketplaceLockServerWithRevision(t, func() { requests.Add(1) }, func(revision *store.AssessedResourceRevision) {
		activeDigest = string(revision.ArchiveDigest)
	})
	defer server.Close()
	authority := canonicalTempDir(t)
	orgPath := filepath.Join(authority, "config.yaml")
	writeFile(t, orgPath, "apiVersion: agent-marketplace/v4\nsources:\n  hosted: {marketplace: "+server.URL+"}\nresources:\n  hosted: {include: [tools/skill/review]}\n")
	config.SetTestOrganizationConfigPath(t, orgPath)
	writeConfig(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	orphanArchive, err := marketplace.DefaultCache().WriteArtifact("sha256:"+strings.Repeat("f", 64), []byte("preserve-artifact"))
	if err != nil {
		t.Fatal(err)
	}
	orphanRegistry := filepath.Join(cache.CacheDir(), cache.HashURL("https://git.example.com/orphan.git"), "main", ".gitkeep")
	writeFile(t, orphanRegistry, "preserve-registry\n")
	withWorkingDir(t, t.TempDir())
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("seed reachable Marketplace artifact: %v\n%s", err, output)
	}
	requests.Store(0)
	injector := &gcPreflightPolicyInjector{path: filepath.Join(authority, "lock.yaml"), contents: []byte("not: [valid\n")}
	if configChange {
		original, err := os.ReadFile(orgPath)
		if err != nil {
			t.Fatal(err)
		}
		injector.path = orgPath
		injector.contents = append(original, []byte("harnesses: [factory, devin]\n")...)
	}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(injector, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	var out strings.Builder
	err = runGC(context.Background(), &out, false)
	if !injector.mutated.Load() || injector.failed != nil {
		t.Fatalf("test did not deploy lock after preflight: %v", injector.failed)
	}
	if !errors.Is(err, dependencytxn.ErrGenerationConflict) {
		t.Fatalf("gc accepted changed policy after preflight: %v\n%s", err, out.String())
	}
	if requests.Load() != 0 {
		t.Fatalf("gc made %d network requests", requests.Load())
	}
	if changed, err := os.ReadFile(injector.path); err != nil || !bytes.Equal(changed, injector.contents) {
		t.Fatalf("gc rewrote changed policy: %v", err)
	}
	for path, want := range map[string]string{orphanArchive: "preserve-artifact", orphanRegistry: "preserve-registry\n"} {
		if got, readErr := os.ReadFile(path); readErr != nil || string(got) != want {
			t.Fatalf("gc deleted %s after organization lock appeared: %v\n%s", path, readErr, got)
		}
	}
	if _, err := os.Stat(marketplace.DefaultCache().PlaceholderArchivePath(activeDigest)); err != nil {
		t.Fatalf("gc lost the active Marketplace archive: %v", err)
	}
}

func TestGcCommandRemovesInactiveHashDirectoriesAndIsIdempotent(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  security: {git: ssh://git@example.com/security.git, ref: main}
`)
	writeFile(t, filepath.Join(homeDir, ".agents", "lock.yaml"), "apiVersion: agent-marketplace-lock/v1\nscope: user\n")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  hosted: {git: ssh://git@example.com/repo-skills.git, ref: main}
`)
	writeFile(t, filepath.Join(repoRoot, ".agents", "lock.yaml"), "apiVersion: agent-marketplace-lock/v1\nscope: repo\n")

	activeCache := filepath.Join(cache.CacheDir(), cache.HashURL("ssh://git@example.com/repo-skills.git"))
	orphanCache := filepath.Join(cache.CacheDir(), cache.HashURL("https://git.example.com/legacy-skills.git"))

	writeFile(t, filepath.Join(activeCache, "main", ".gitkeep"), "active\n")
	writeFile(t, filepath.Join(activeCache, "old-tag", ".gitkeep"), "still active because url hash is configured\n")
	writeFile(t, filepath.Join(orphanCache, "main", ".gitkeep"), "orphan\n")

	withWorkingDir(t, repoRoot)

	output, err := executeCommand("gc")
	if err != nil {
		t.Fatalf("expected gc to succeed: %v\n%s", err, output)
	}

	if !strings.Contains(output, orphanCache) {
		t.Fatalf("expected gc output to mention removed orphan cache %q, got:\n%s", orphanCache, output)
	}

	if !strings.Contains(output, "Removed 1 cache entries") {
		t.Fatalf("expected removal summary in output, got:\n%s", output)
	}

	if _, err := os.Stat(orphanCache); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected orphan cache to be removed, stat err=%v", err)
	}

	if _, err := os.Stat(filepath.Join(activeCache, "old-tag")); err != nil {
		t.Fatalf("expected active registry cache refs to remain: %v", err)
	}

	output, err = executeCommand("gc")
	if err != nil {
		t.Fatalf("expected second gc run to succeed: %v\n%s", err, output)
	}

	if !strings.Contains(output, "Removed 0 cache entries") {
		t.Fatalf("expected idempotent second run summary, got:\n%s", output)
	}
}

// spec: cache-garbage-collection/configuration-or-lock-changes-while-waiting-for-lease
func TestGcCommandReadsDeployedLockChangedWhileWaitingForLease(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	repoRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), `apiVersion: agent-marketplace/v4
sources:
  kept: {git: ssh://git@example.com/kept.git, ref: main}
`)
	lockPath := filepath.Join(homeDir, ".agents", "lock.yaml")
	writeFile(t, lockPath, "apiVersion: agent-marketplace-lock/v1\nscope: user\n")

	kept := filepath.Join(cache.CacheDir(), cache.HashURL("ssh://git@example.com/kept.git"), "main", ".gitkeep")
	orphan := filepath.Join(cache.CacheDir(), cache.HashURL("https://git.example.com/orphan.git"), "main", ".gitkeep")
	for _, path := range []string{kept, orphan} {
		writeFile(t, path, "cache\n")
	}

	withWorkingDir(t, repoRoot)

	release, err := cache.AcquireExactGitNamespaceLeaseWithContext(context.Background())
	if err != nil {
		t.Fatalf("acquire shared exact lease: %v", err)
	}
	gcDone := make(chan struct{})
	var output string
	var gcErr error
	go func() {
		defer close(gcDone)
		output, gcErr = executeCommand("gc")
	}()
	time.Sleep(200 * time.Millisecond)
	writeFile(t, lockPath, "apiVersion: agent-marketplace-lock/v1\nscope: user\nregistries: [\n")
	release()
	<-gcDone

	if gcErr == nil {
		t.Fatalf("gc succeeded after deployed lock turned malformed while waiting for its lease:\n%s", output)
	}
	for _, path := range []string{kept, orphan} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("fail-closed gc deleted %q: %v", path, err)
		}
	}
}

type dialGuardTransport struct {
	dialed *atomic.Int32
}

func (g dialGuardTransport) RoundTrip(*http.Request) (*http.Response, error) {
	g.dialed.Add(1)
	return nil, errors.New("gc made an unexpected network request")
}

type organizationMarketplaceGCFixture struct {
	authority   string
	lockPath    string
	cache       *marketplace.Cache
	dialed      *atomic.Int32
	beforeNames []string
	beforeMod   time.Time
}

func newOrganizationMarketplaceGCFixture(t *testing.T, orgConfig, orgLock string) *organizationMarketplaceGCFixture {
	t.Helper()
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(homeDir, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(homeDir, "state"))

	dialed := &atomic.Int32{}
	transport := http.DefaultTransport
	http.DefaultTransport = dialGuardTransport{dialed: dialed}
	t.Cleanup(func() { http.DefaultTransport = transport })

	authority := canonicalTempDir(t)
	writeConfig(t, filepath.Join(authority, "config.yaml"), orgConfig)
	fixture := &organizationMarketplaceGCFixture{
		authority: authority,
		lockPath:  filepath.Join(authority, "lock.yaml"),
		cache:     marketplace.DefaultCache(),
		dialed:    dialed,
	}
	if orgLock != "" {
		writeFile(t, fixture.lockPath, orgLock)
	}
	config.SetTestOrganizationConfigPath(t, filepath.Join(authority, "config.yaml"))

	entries, err := os.ReadDir(authority)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		fixture.beforeNames = append(fixture.beforeNames, entry.Name())
	}
	info, err := os.Stat(authority)
	if err != nil {
		t.Fatal(err)
	}
	fixture.beforeMod = info.ModTime()

	repoRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	withWorkingDir(t, repoRoot)
	return fixture
}

func (f *organizationMarketplaceGCFixture) assertOrganizationDirUnchanged(t *testing.T) {
	t.Helper()
	if got := f.dialed.Load(); got != 0 {
		t.Fatalf("gc made %d network requests", got)
	}
	entries, err := os.ReadDir(f.authority)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(f.beforeNames, names) {
		t.Fatalf("organization directory listing changed: %v -> %v", f.beforeNames, names)
	}
	info, err := os.Stat(f.authority)
	if err != nil {
		t.Fatal(err)
	}
	if !f.beforeMod.Equal(info.ModTime()) {
		t.Fatalf("organization directory mtime changed: %v -> %v", f.beforeMod, info.ModTime())
	}
}

// spec: cache-garbage-collection/organization-marketplace-without-a-lock
func TestGcCommandV4OrganizationMarketplaceWithoutLockCollects(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture := newOrganizationMarketplaceGCFixture(t, `apiVersion: agent-marketplace/v4
sources:
  organization: {marketplace: https://marketplace.invalid}
`, "")

	contentDigest := "sha256:" + strings.Repeat("1", 64)
	referencedArchive := "sha256:" + strings.Repeat("2", 64)
	orphanArchive := "sha256:" + strings.Repeat("3", 64)
	revision := testAssessedMarketplaceRevision(t, store.ResourceRevision{
		Coordinate:    store.ResourceCoordinate{Marketplace: "mp", Registry: "src", Kind: "skill", Name: "review"},
		ContentDigest: store.RevisionDigest(contentDigest),
		ArchiveDigest: store.ArchiveDigest(referencedArchive),
	})
	if _, err := fixture.cache.WriteResourceRevision("https://marketplace.invalid", "src", "skill", "review", contentDigest, revision); err != nil {
		t.Fatalf("WriteResourceRevision: %v", err)
	}
	if _, err := fixture.cache.WriteArtifact(referencedArchive, []byte("referenced")); err != nil {
		t.Fatalf("WriteArtifact referenced: %v", err)
	}
	if _, err := fixture.cache.WriteArtifact(orphanArchive, []byte("orphan")); err != nil {
		t.Fatalf("WriteArtifact orphan: %v", err)
	}

	output, err := executeCommand("gc")
	if err != nil {
		t.Fatalf("expected gc to collect with a lock-free organization Marketplace source: %v\n%s", err, output)
	}
	orphanDir := filepath.Dir(fixture.cache.ArtifactPath(orphanArchive))
	if !strings.Contains(output, orphanDir) || !strings.Contains(output, "Removed 1 marketplace artifact directories") {
		t.Fatalf("expected marketplace orphan removal in output, got:\n%s", output)
	}
	if _, err := os.Stat(fixture.cache.ArtifactPath(referencedArchive)); err != nil {
		t.Fatalf("active marketplace artifact was removed: %v", err)
	}
	if _, err := os.Stat(orphanDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected marketplace orphan to be removed, stat err=%v", err)
	}
	fixture.assertOrganizationDirUnchanged(t)
}

// spec: cache-garbage-collection/organization-marketplace-with-empty-cache
func TestGcCommandV4OrganizationMarketplaceEmptyCacheIsNoop(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture := newOrganizationMarketplaceGCFixture(t, `apiVersion: agent-marketplace/v4
sources:
  organization: {marketplace: https://marketplace.invalid}
`, "")

	output, err := executeCommand("gc")
	if err != nil {
		t.Fatalf("expected gc to collect an empty organization Marketplace cache: %v\n%s", err, output)
	}
	if !strings.Contains(output, "Removed 0 cache entries") || !strings.Contains(output, "Removed 0 marketplace artifact directories") {
		t.Fatalf("expected zero removals in output, got:\n%s", output)
	}
	if _, err := os.Lstat(fixture.lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("organization acquisition lock created: %v", err)
	}
	fixture.assertOrganizationDirUnchanged(t)
}

// spec: cache-garbage-collection/trusted-organization-lock-retains-exact-archive
func TestGcCommandV4OrganizationMarketplaceTrustedLockRetainsExactReferences(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	referencedArchive := "sha256:" + strings.Repeat("2", 64)
	orphanArchive := "sha256:" + strings.Repeat("3", 64)
	fixture := newOrganizationMarketplaceGCFixture(t, `apiVersion: agent-marketplace/v4
sources:
  organization: {marketplace: https://marketplace.invalid}
resources:
  organization:
    include: [src/skill/review]
`, `apiVersion: agent-marketplace-lock/v2
scope: organization
marketplaces:
  - url: https://marketplace.invalid
    instance_id: mp
    registry_bindings:
      - name: src
        registry_id: src-id
    resources:
      - registry_name: src
        registry_id: src-id
        kind: skill
        name: review
        revision: rev-a
        content_digest: sha256:1111111111111111111111111111111111111111111111111111111111111111
        archive_digest: `+referencedArchive+`
        acquisition: mirror
`)
	lockBytes, err := os.ReadFile(fixture.lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.cache.WriteArtifact(referencedArchive, []byte("referenced")); err != nil {
		t.Fatalf("WriteArtifact referenced: %v", err)
	}
	if _, err := fixture.cache.WriteArtifact(orphanArchive, []byte("orphan")); err != nil {
		t.Fatalf("WriteArtifact orphan: %v", err)
	}

	output, err := executeCommand("gc")
	if err != nil {
		t.Fatalf("expected gc to collect under the trusted organization lock: %v\n%s", err, output)
	}
	if _, err := os.Stat(fixture.cache.ArtifactPath(referencedArchive)); err != nil {
		t.Fatalf("locked marketplace archive was removed: %v", err)
	}
	if _, err := os.Stat(fixture.cache.ArtifactPath(orphanArchive)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected unreferenced marketplace archive to be removed, stat err=%v", err)
	}
	got, err := os.ReadFile(fixture.lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(lockBytes) || fmt.Sprintf("%x", sha256.Sum256(got)) != fmt.Sprintf("%x", sha256.Sum256(lockBytes)) {
		t.Fatal("organization acquisition lock changed")
	}
	fixture.assertOrganizationDirUnchanged(t)
}

// spec: cache-garbage-collection/mismatched-organization-lock
func TestGcCommandV4OrganizationMarketplaceLockMismatchFailsClosed(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture := newOrganizationMarketplaceGCFixture(t, `apiVersion: agent-marketplace/v4
sources:
  organization: {marketplace: https://marketplace.invalid}
`, `apiVersion: agent-marketplace-lock/v2
scope: organization
marketplaces:
  - url: https://other-marketplace.invalid
    instance_id: other
`)

	contentDigest := "sha256:" + strings.Repeat("1", 64)
	referencedArchive := "sha256:" + strings.Repeat("2", 64)
	orphanArchive := "sha256:" + strings.Repeat("3", 64)
	revision := testAssessedMarketplaceRevision(t, store.ResourceRevision{
		Coordinate:    store.ResourceCoordinate{Marketplace: "mp", Registry: "src", Kind: "skill", Name: "review"},
		ContentDigest: store.RevisionDigest(contentDigest),
		ArchiveDigest: store.ArchiveDigest(referencedArchive),
	})
	if _, err := fixture.cache.WriteResourceRevision("https://marketplace.invalid", "src", "skill", "review", contentDigest, revision); err != nil {
		t.Fatalf("WriteResourceRevision: %v", err)
	}
	for _, artifact := range []string{referencedArchive, orphanArchive} {
		if _, err := fixture.cache.WriteArtifact(artifact, []byte("cache")); err != nil {
			t.Fatalf("WriteArtifact: %v", err)
		}
	}

	output, err := executeCommand("gc")
	if err == nil || !strings.Contains(err.Error(), "v4.marketplace-lock-mismatch") {
		t.Fatalf("gc error = %v\n%s; want mismatched organization Marketplace lock rejection", err, output)
	}
	for _, artifact := range []string{referencedArchive, orphanArchive} {
		if _, statErr := os.Stat(fixture.cache.ArtifactPath(artifact)); statErr != nil {
			t.Fatalf("mismatched lock mutated marketplace cache %q: %v", artifact, statErr)
		}
	}
	fixture.assertOrganizationDirUnchanged(t)
}
