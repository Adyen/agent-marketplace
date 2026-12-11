package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/lifecycle"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestUpdateCommandRefreshesPinnedRefsAndSyncsWithoutChangingConfig(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v1", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills v1")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, configPath, `
apiVersion: agent-marketplace/v4
sources:
  infra:
    git: file://`+origin+`
    ref: main
resources:
  infra:
    include: [skill/vm-lifecycle]
`)

	withWorkingDir(t, repoRoot)

	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("expected initial sync to succeed: %v\n%s", err, output)
	}

	beforeConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("expected config to be readable before update: %v", err)
	}
	beforeLock := readLockDocument(t, filepath.Join(repoRoot, ".agents", "lock.yaml"))

	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v2", []string{"openstack"})
	commitAndPushAll(t, working, "Update infra skills")

	output, err := executeCommand("update")
	if err != nil {
		t.Fatalf("expected update command to succeed: %v\n%s", err, output)
	}

	afterConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("expected config to be readable after update: %v", err)
	}

	if string(afterConfig) != string(beforeConfig) {
		t.Fatalf("expected update without --bump to keep config unchanged\nbefore:\n%s\nafter:\n%s", beforeConfig, afterConfig)
	}

	afterLock := readLockDocument(t, filepath.Join(repoRoot, ".agents", "lock.yaml"))
	if len(beforeLock.Registries) != 1 || len(afterLock.Registries) != 1 || beforeLock.Registries[0].Commit == afterLock.Registries[0].Commit {
		t.Fatalf("update did not advance exact lock: before=%+v after=%+v", beforeLock.Registries, afterLock.Registries)
	}
}

// spec: update-output/verbose-organization-pin-output-omits-owner-guidance
func TestUpdateSupportsV4GitSourcesWithTransientOrganizationMarketplace(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))

	server := newV4MarketplaceLockServer(t)
	defer server.Close()
	authority := t.TempDir()
	orgPath := filepath.Join(authority, "config.yaml")
	writeFile(t, orgPath, `apiVersion: agent-marketplace/v4
sources:
  hosted: {marketplace: `+server.URL+`}
resources:
  hosted: {include: [tools/skill/review]}
`)
	if err := os.Chmod(authority, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(authority, 0o700) })
	config.SetTestOrganizationConfigPath(t, orgPath)

	origin, working := createBareRepoWithWorkingClone(t, "awesome-ai.git")
	gitOrigin := "file://" + origin
	writeSkillAt(t, working, "teams/development/plugins/dev-engineering", "caveman", "Caveman")
	writeSkillAt(t, working, "teams/common/genai", "genai-architect", "Architect")
	writeSkillAt(t, working, "teams/platform-excellence/plugins/platform-monitoring", "adyen-runbook-builder", "Runbook")
	commitAndPushAll(t, working, "seed v4 sources")

	repo := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repo, ".agents", "config.yaml")
	writeConfig(t, configPath, `apiVersion: agent-marketplace/v4
sources:
  awesome-ai:
    git: `+gitOrigin+`
    ref: main
    path: teams/development/plugins/dev-engineering
  awesome-ai-2:
    git: `+gitOrigin+`
    ref: main
    path: teams/common/genai
  awesome-ai-3:
    git: `+gitOrigin+`
    ref: main
    path: teams/platform-excellence/plugins/platform-monitoring/skills/adyen-runbook-builder
resources:
  awesome-ai:
    exclude: [skill/caveman]
  awesome-ai-2:
    include: [skill/genai-architect]
  awesome-ai-3:
    include: [skill/adyen-runbook-builder]
harnesses: [factory, windsurf]
`)
	withWorkingDir(t, repo)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	beforeConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(repo, ".agents", "lock.yaml")
	beforeLock := readLockDocument(t, lockPath)
	if len(beforeLock.Registries) != 1 || len(beforeLock.Registries[0].Roots) != 3 {
		t.Fatalf("initial lock does not represent all v4 sources: %#v", beforeLock.Registries)
	}

	writeSkillAt(t, working, "teams/common/genai", "genai-architect", "Architect v2")
	commitAndPushAll(t, working, "advance v4 sources")

	output, err := executeCommand("update", "--verbose")
	if err != nil {
		t.Fatalf("update: %v\n%s", err, output)
	}
	if !strings.Contains(output, "Organization-managed Marketplace pins: 1") || !strings.Contains(output, `"skill"/"review": not checked (organization-managed)`) {
		t.Fatalf("verbose update did not explain and list the organization pin:\n%s", output)
	}
	if strings.Contains(output, "Ask your organization config owner") {
		t.Fatalf("verbose update includes organization config owner guidance:\n%s", output)
	}
	afterConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterConfig, beforeConfig) {
		t.Fatalf("update changed authored v4 config:\nbefore:\n%s\nafter:\n%s", beforeConfig, afterConfig)
	}
	afterLock := readLockDocument(t, lockPath)
	if len(afterLock.Registries) != 1 || afterLock.Registries[0].Commit == beforeLock.Registries[0].Commit || len(afterLock.Registries[0].Roots) != 3 {
		t.Fatalf("update did not advance the shared repository while retaining all roots: before=%#v after=%#v", beforeLock.Registries, afterLock.Registries)
	}
	if _, err := os.Lstat(filepath.Join(authority, "lock.yaml")); !os.IsNotExist(err) {
		t.Fatalf("update wrote organization lock: %v", err)
	}
}

func TestUpdateCommandWithBumpUpdatesRepoConfigRefAndSyncsNewCache(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v1.0", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills v1.0")
	createAndPushTag(t, working, "v1.0")

	writeSkill(t, working, "vm-lifecycle", "VM lifecycle v1.1", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills v1.1")
	createAndPushTag(t, working, "v1.1")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, configPath, `
apiVersion: agent-marketplace/v4
sources:
  infra:
    git: file://`+origin+`
    ref: v1.0
resources:
  infra:
    include: [skill/vm-lifecycle]
`)

	withWorkingDir(t, repoRoot)

	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("expected initial sync to succeed: %v\n%s", err, output)
	}

	assertSymlinkTarget(t, filepath.Join(repoRoot, ".agents", "skills", "vm-lifecycle"), filepath.Join(cache.RegistryCachePath(origin, "v1.0"), "skills", "vm-lifecycle"))

	originalConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	originalCommit := lifecycle.CommitDependencyTransaction
	transactionObserved := false
	lifecycle.CommitDependencyTransaction = func(ctx context.Context, stateDir string, desired []dependencytxn.DesiredFile, opts ...dependencytxn.Option) (dependencytxn.Result, error) {
		current, readErr := os.ReadFile(configPath)
		if readErr != nil || !bytes.Equal(current, originalConfig) {
			t.Fatalf("repo config changed before dependency transaction: %q, %v", current, readErr)
		}
		foundConfig, foundLock := false, false
		for _, file := range desired {
			foundConfig = foundConfig || filepath.Base(file.Path) == "config.yaml" && bytes.Contains(file.Bytes, []byte("ref: v1.1"))
			foundLock = foundLock || filepath.Base(file.Path) == "lock.yaml" && bytes.Contains(file.Bytes, []byte("ref: v1.1"))
		}
		transactionObserved = foundConfig && foundLock
		return originalCommit(ctx, stateDir, desired, opts...)
	}
	t.Cleanup(func() { lifecycle.CommitDependencyTransaction = originalCommit })

	output, err := executeCommand("update", "--bump")
	if err != nil {
		t.Fatalf("expected update --bump to succeed: %v\n%s", err, output)
	}
	if !transactionObserved {
		t.Fatal("update --bump did not commit config and lock in one transaction")
	}

	cfg, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatalf("expected updated repo config to load: %v", err)
	}

	if got, want := cfg.Registries[0].Ref, "v1.1"; got != want {
		t.Fatalf("expected bumped ref %q, got %q", want, got)
	}

	locked := readLockDocument(t, filepath.Join(repoRoot, ".agents", "lock.yaml"))
	if len(locked.Registries) != 1 || locked.Registries[0].Ref != "v1.1" {
		t.Fatalf("bumped lock = %+v, want ref v1.1", locked.Registries)
	}

}

func TestUpdateBumpHonorsScopeAndDirectTarget(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	targetOrigin, targetWorking := createBareRepoWithWorkingClone(t, "bump-target.git")
	writeSkill(t, targetWorking, "target", "Target v1", nil)
	commitAndPushAll(t, targetWorking, "target v1")
	createAndPushTag(t, targetWorking, "v1.0")
	writeSkill(t, targetWorking, "target", "Target v1.1", nil)
	commitAndPushAll(t, targetWorking, "target v1.1")
	createAndPushTag(t, targetWorking, "v1.1")

	otherOrigin, otherWorking := createBareRepoWithWorkingClone(t, "bump-other.git")
	writeSkill(t, otherWorking, "other", "Other v1", nil)
	commitAndPushAll(t, otherWorking, "other v1")
	createAndPushTag(t, otherWorking, "v1.0")
	writeSkill(t, otherWorking, "other", "Other v1.1", nil)
	commitAndPushAll(t, otherWorking, "other v1.1")
	createAndPushTag(t, otherWorking, "v1.1")

	repo := filepath.Join(t.TempDir(), "repo")
	repoConfig := filepath.Join(repo, ".agents", "config.yaml")
	writeConfig(t, repoConfig, "apiVersion: agent-marketplace/v4\nharnesses: [claude]\nsources:\n  target:\n    git: file://"+targetOrigin+"\n    ref: v1.0\n  other:\n    git: file://"+otherOrigin+"\n    ref: v1.0\nresources:\n  target:\n    include: [skill/target]\n  other:\n    include: [skill/other]\n")
	withWorkingDir(t, repo)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	beforeOther, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(beforeOther.Registries) != 2 {
		t.Fatalf("unexpected initial registries: %+v", beforeOther.Registries)
	}

	output, err := executeCommand("update", "--bump", "--scope", "repo", "--registry", targetOrigin, "--ref", "v1.0", "--path", ".", "--kind", "skill", "target")
	if err != nil {
		t.Fatalf("targeted bump: %v\n%s", err, output)
	}
	after, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatal(err)
	}
	refs := make(map[string]string)
	for _, registry := range after.Registries {
		refs[registry.URL] = registry.Ref
	}
	if got := refs["file://"+targetOrigin]; got != "v1.1" {
		t.Fatalf("target ref = %q, want v1.1", got)
	}
	if got := refs["file://"+otherOrigin]; got != "v1.0" {
		t.Fatalf("unrelated ref mutated by targeted bump: %q", got)
	}
}

// spec: resource-selection/ref-bumping-leaves-a-full-commit-pin-unchanged
func TestUpdateBumpLeavesFullCommitPinUnchanged(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	t.Setenv("HOME", t.TempDir())

	origin, working := createBareRepoWithWorkingClone(t, "pinned-infra.git")
	writeSkill(t, working, "vm-lifecycle", "Pinned content", nil)
	runGit(t, working, "add", ".")
	runGit(t, working, "commit", "-m", "pinned content")
	pinned := strings.TrimPrefix(gitHeadCommit(t, working), "sha1:")
	// The version pattern needs a trailing number; retry until the commit ID
	// ends in a decimal digit, which most IDs do.
	for attempt := 0; strings.TrimRight(pinned, "0123456789") == pinned; attempt++ {
		if attempt == 64 {
			t.Fatal("could not create a commit ID that ends in a digit")
		}
		runGit(t, working, "commit", "--allow-empty", "-m", "retry")
		pinned = strings.TrimPrefix(gitHeadCommit(t, working), "sha1:")
	}
	runGit(t, working, "push", "origin", "main")
	prefix := strings.TrimRight(pinned, "0123456789")
	// One digit longer than the commit's numeric suffix: numerically larger,
	// and too long for Git to read the tag name as an object ID.
	lookalike := prefix + strings.Repeat("9", len(pinned)-len(prefix)+1)

	writeSkill(t, working, "vm-lifecycle", "Lookalike tag content", nil)
	commitAndPushAll(t, working, "lookalike tag content")
	createAndPushTag(t, working, lookalike)
	// Control: an ordinary version ref of the same registry still bumps.
	createAndPushTag(t, working, "v0")
	createAndPushTag(t, working, "v1")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, configPath, `
apiVersion: agent-marketplace/v4
harnesses: [factory]
sources:
  pinned:
    git: file://`+origin+`
    ref: `+pinned+`
  versioned:
    git: file://`+origin+`
    ref: v0
resources:
  pinned:
    include: [skill/vm-lifecycle]
`)
	withWorkingDir(t, repoRoot)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	skillPath := filepath.Join(repoRoot, ".factory", "skills", "vm-lifecycle", "SKILL.md")
	beforeConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}

	output, err := executeCommand("update", "--bump")
	if err != nil {
		t.Fatalf("update --bump: %v\n%s", err, output)
	}
	if !strings.Contains(output, "refs bumped: 1\n") {
		t.Fatalf("control: the version ref was not bumped exactly once:\n%s", output)
	}
	afterConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	wantConfig := strings.Replace(string(beforeConfig), "ref: v0\n", "ref: v1\n", 1)
	if wantConfig == string(beforeConfig) || string(afterConfig) != wantConfig {
		t.Fatalf("update --bump must rewrite only the version ref\nbefore:\n%s\nafter:\n%s", beforeConfig, afterConfig)
	}
	locked := false
	for _, registry := range readLockDocument(t, filepath.Join(repoRoot, ".agents", "lock.yaml")).Registries {
		if registry.Ref == pinned {
			locked = true
			if registry.Commit.String() != "sha1:"+pinned {
				t.Fatalf("lock moved the commit pin to %s", registry.Commit)
			}
		}
	}
	if !locked {
		t.Fatalf("lock has no entry for the commit pin %s", pinned)
	}
	installed, err := os.ReadFile(skillPath)
	if err != nil || !strings.Contains(string(installed), "Pinned content") {
		t.Fatalf("installed skill changed: %v\n%s", err, installed)
	}
}

// spec: update-output/cached-pinned-revision-is-usable
// spec: update-output/lock-and-outputs-agree-after-a-partial-update
// spec: update-output/missing-resource-preview-retains-state-and-reports-other-candidates
// spec: update-output/applied-diffs-retain-partial-update-behavior
func TestUpdateCacheOnlyRemovedMarketplacePinPassesSyncCheck(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	server := newV4UpdateServer(t, "stay", "gone")
	writeConfig(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources:\n  mp: {marketplace: "+server.URL+"}\n")
	repo := t.TempDir()
	withWorkingDir(t, repo)
	for _, name := range []string{"stay", "gone"} {
		if output, err := executeCommand("install", "--scope", "repo", "tools/skill/"+name, "--marketplace", "mp", "--yes"); err != nil {
			t.Fatalf("install %s: %v\n%s", name, err, output)
		}
	}
	lockPath := filepath.Join(repo, ".agents", "lock.yaml")
	goneBefore := commandLockResource(t, lockPath, "gone")
	if goneBefore == nil {
		t.Fatal("user lock has no gone record after install")
	}

	delete(server.resources, "gone")
	server.setSkill(t, "stay", "stay body v2")
	before := snapshotConsumerTree(t, repo)
	for _, args := range [][]string{nil, {"--include-diff"}} {
		output, err := updateDryRun(t, args...)
		if err != nil {
			t.Fatalf("update preview %v failed: %v\n%s", args, err, output)
		}
		for _, want := range []string{
			"Marketplace pins proposed for update: 1",
			"pinned revision kept",
			"agent-marketplace remove gone",
		} {
			if !strings.Contains(output, want) {
				t.Fatalf("update preview %v does not contain %q:\n%s", args, want, output)
			}
		}
		if len(args) > 0 && !strings.Contains(output, "+stay body v2") {
			t.Fatalf("update preview %v omitted the content diff:\n%s", args, output)
		}
		assertTreesIdentical(t, "consumer", before, snapshotConsumerTree(t, repo))
	}

	output, err := executeCommand("update", "--include-diff")
	if err != nil || !strings.Contains(output, "Marketplace pins updated: 1") ||
		!strings.Contains(output, "src/skill/gone") || !strings.Contains(output, "agent-marketplace remove gone") ||
		!strings.Contains(output, "+stay body v2") {
		t.Fatalf("update did not report the eligible pin and removal warning: %v\n%s", err, output)
	}
	goneAfter := commandLockResource(t, lockPath, "gone")
	if goneAfter == nil || !reflect.DeepEqual(*goneAfter, *goneBefore) {
		t.Fatalf("missing pin lock entry changed: got %#v, want %#v", goneAfter, goneBefore)
	}

	if checkOutput, checkErr := executeCommand("sync", "--check"); checkErr != nil || strings.Contains(checkOutput, "out of sync") {
		t.Fatalf("sync --check after cache-only partial update = (%v):\n%s", checkErr, checkOutput)
	}
}

func commandLockResource(t *testing.T, lockPath, name string) *lockfile.MarketplaceResourceLock {
	t.Helper()
	doc := readLockDocument(t, lockPath)
	for i := range doc.Marketplaces {
		for j := range doc.Marketplaces[i].Resources {
			if doc.Marketplaces[i].Resources[j].Name == name {
				return &doc.Marketplaces[i].Resources[j]
			}
		}
	}
	return nil
}

type v4UpdateResource struct {
	revision store.AssessedResourceRevision
	raw      []byte
	archive  string
	missing  atomic.Bool
}

type v4UpdateServer struct {
	*httptest.Server
	resources map[string]*v4UpdateResource
}

func (f *v4UpdateServer) setSkill(t *testing.T, name, body string) {
	t.Helper()
	canonical, err := hccartifact.FromIR(ir.NewSkill(name, name+" description", body, nil, nil, ir.SourceRef{}))
	if err != nil {
		t.Fatal(err)
	}
	canonical.Manifest.RegistryID = "src"
	canonical.Manifest.RegistrySlug = "tools"
	raw, archiveDigest, err := hccartifact.Encode(canonical)
	if err != nil {
		t.Fatal(err)
	}
	resource := f.resources[name]
	if resource == nil {
		resource = &v4UpdateResource{}
		f.resources[name] = resource
	}
	resource.raw = raw
	resource.archive = archiveDigest
	resource.revision = testAssessedMarketplaceRevision(t, store.ResourceRevision{
		Coordinate:    store.ResourceCoordinate{Marketplace: "mp", Registry: "src", Kind: "skill", Name: name},
		ContentDigest: store.RevisionDigest(canonical.Manifest.ContentDigest),
		ArchiveDigest: store.ArchiveDigest(archiveDigest),
	})
}

func newV4UpdateServer(t *testing.T, names ...string) *v4UpdateServer {
	t.Helper()
	fake := &v4UpdateServer{resources: map[string]*v4UpdateResource{}}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/.well-known/agent-marketplace.json":
			_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("mp", "http://"+r.Host))
		case strings.HasPrefix(r.URL.Path, "/api/v1/registries/"):
			_ = json.NewEncoder(w).Encode(mpapi.RegistryDTO{ID: "src", Slug: "tools", Origins: []string{"https://example.com/tools.git"}, Ref: "main", Roots: []store.RegistryRoot{{Path: ".agents"}}, Acquisition: store.AcquisitionMirror, Listed: true})
		case strings.HasPrefix(r.URL.Path, "/api/v1/resources/"):
			segments := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/resources/"), "/")
			if len(segments) < 3 || (segments[0] != "tools" && segments[0] != "src") {
				http.NotFound(w, r)
				return
			}
			resource, ok := fake.resources[segments[2]]
			latest := len(segments) == 3
			exact := len(segments) == 5 && segments[3] == "revisions" && ok && segments[4] == string(resource.revision.ContentDigest)
			if (latest && (!ok || resource.missing.Load())) || (!latest && !exact) {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(resource.revision)
		case strings.HasPrefix(r.URL.Path, "/api/v1/artifacts/sha256/"):
			for _, resource := range fake.resources {
				if strings.TrimPrefix(resource.archive, "sha256:") == strings.TrimPrefix(r.URL.Path, "/api/v1/artifacts/sha256/") {
					w.Header().Set("Content-Type", "application/vnd.agent-marketplace.artifact.v1.tar+gzip")
					_, _ = w.Write(resource.raw)
					return
				}
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fake.Close)
	for _, name := range names {
		fake.setSkill(t, name, name+" body v1")
	}
	return fake
}

func createAndPushTag(t *testing.T, repoDir, tag string) {
	t.Helper()

	runGit(t, repoDir, "tag", tag)
	runGit(t, repoDir, "push", "origin", tag)
}
