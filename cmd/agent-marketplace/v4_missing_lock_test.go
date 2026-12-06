package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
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

// spec: command-error-output/a-marketplace-endpoint-missing-from-the-lock-names-the-command-that-records-it
func TestWritingCommandsCreateMissingV4MarketplaceLock(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	for _, command := range []string{"sync", "update", "lock"} {
		for _, scope := range []lockfile.Scope{lockfile.ScopeUser, lockfile.ScopeRepo} {
			t.Run(command+"/"+string(scope), func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("HOME", home)
				t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
				t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
				server := newV4MarketplaceLockServer(t)
				defer server.Close()
				repo := t.TempDir()
				configRoot := repo
				if scope == lockfile.ScopeUser {
					configRoot = home
				}
				configPath := filepath.Join(configRoot, ".agents", "config.yaml")
				writeConfig(t, configPath, `apiVersion: agent-marketplace/v4
harnesses: [factory]
sources:
  hosted: {marketplace: `+server.URL+`}
resources:
  hosted: {include: [tools/skill/review]}
				`)
				before, err := os.ReadFile(configPath)
				if err != nil {
					t.Fatal(err)
				}
				withWorkingDir(t, repo)
				if command == "sync" && scope == lockfile.ScopeRepo {
					output, err := executeCommand("doctor")
					if err != nil {
						t.Fatalf("doctor: %v\n%s", err, output)
					}
					if !strings.Contains(output, "v4.marketplace-lock-required") {
						t.Fatalf("doctor did not report the missing Marketplace lock:\n%s", output)
					}
					start := strings.Index(output, "hint: ")
					if start < 0 {
						t.Fatalf("doctor did not print a lock-bootstrap hint:\n%s", output)
					}
					end := strings.IndexByte(output[start:], '\n')
					hint := output[start:]
					if end >= 0 {
						hint = hint[:end]
					}
					for _, want := range []string{
						"Run `agent-marketplace sync` while online",
						"(not with `--check`, `--locked`, or `--offline`)",
						"to add selected Marketplace resources to .agents/lock.yaml, then commit .agents/lock.yaml.",
					} {
						if !strings.Contains(hint, want) {
							t.Fatalf("missing-lock hint lacks %q: %s", want, hint)
						}
					}
				}

				output, err := executeCommand(command)
				if err != nil {
					t.Fatalf("%s: %v\n%s", command, err, output)
				}
				after, err := os.ReadFile(configPath)
				if err != nil || string(after) != string(before) {
					t.Fatalf("%s changed authored config: %v\nbefore:\n%s\nafter:\n%s", command, err, before, after)
				}
				doc := readLockDocument(t, filepath.Join(configRoot, ".agents", "lock.yaml"))
				if doc.APIVersion != lockfile.APIVersionV2 || doc.Scope != scope || len(doc.Marketplaces) != 1 {
					t.Fatalf("%s lock header = %#v", command, doc)
				}
				locked := doc.Marketplaces[0]
				if locked.URL != server.URL || locked.InstanceID != "mp" || len(locked.Resources) != 1 {
					t.Fatalf("%s Marketplace lock = %#v", command, locked)
				}
				resource := locked.Resources[0]
				if resource.RegistryName != "tools" || resource.RegistryID != "src" || resource.Kind != "skill" || resource.Name != "review" || resource.ArchiveDigest == "" {
					t.Fatalf("%s resource lock = %#v", command, resource)
				}
				if command == "sync" && scope == lockfile.ScopeRepo {
					if _, err := os.Stat(filepath.Join(repo, ".factory", "skills", "review", "SKILL.md")); err != nil {
						t.Fatalf("%s did not materialize review: %v", command, err)
					}
				}
			})
		}
	}
}

// spec: deployed-acquisition-locks/writing-sync-adds-a-missing-selected-resource-and-keeps-existing-pins
// spec: command-error-output/a-resource-missing-from-the-lock-names-its-file-and-the-command-that-records-it
func TestSyncAddsMissingSelectedMarketplaceResourceAndPreservesExistingPins(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture := newMissingMarketplaceResourceFixture(t)
	document := readLockDocument(t, fixture.lockPath)
	oldPin := marketplaceLockResourceByName(t, document, "review")

	output, err := executeCommand("doctor")
	if err != nil {
		t.Fatalf("doctor: %v\n%s", err, output)
	}
	for _, want := range []string{
		"v4.marketplace-lock-mismatch",
		fixture.configPath + ":6:",
		"agent-marketplace sync",
		"while online",
		"commit .agents/lock.yaml",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("doctor output missing %q:\n%s", want, output)
		}
	}

	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("following the hint failed: %v\n%s", err, output)
	}
	output, err = executeCommand("doctor")
	if err != nil || strings.Contains(output, "v4.marketplace-lock-mismatch") {
		t.Fatalf("doctor still reports the lock mismatch after sync: %v\n%s", err, output)
	}
	repaired := readLockDocument(t, fixture.lockPath)
	gotOld := marketplaceLockResourceByName(t, repaired, "review")
	if !reflect.DeepEqual(gotOld, oldPin) {
		t.Fatalf("sync changed the existing pin:\ngot:  %#v\nwant: %#v", gotOld, oldPin)
	}
	if _, ok := marketplaceLockResource(repaired, "second"); !ok {
		t.Fatalf("sync did not add the missing selected resource: %#v", repaired.Marketplaces)
	}
}

// spec: deployed-acquisition-locks/writing-sync-adds-a-missing-selected-resource-and-keeps-existing-pins
func TestSyncRecordsMissingResourceAfterUnrecordedResourceFreeMarketplace(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	document, _, selectedURL := syncRecordsMissingResourceAfterResourceFreeMarketplace(t)
	marketplaceLockResourceByURL(t, document, selectedURL, "second")
}

func syncRecordsMissingResourceAfterResourceFreeMarketplace(t *testing.T) (lockfile.Document, string, string) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))

	resourceFree := newV4MarketplaceLockServerWithIdentity(t, "resource-free", "unused")
	defer resourceFree.Close()

	selected := newV4MarketplaceServerWithResources(t, "selected", []string{"review", "second"}, false, nil, nil)
	defer selected.Close()

	repo := t.TempDir()
	configPath := filepath.Join(repo, ".agents", "config.yaml")
	lockPath := filepath.Join(repo, ".agents", "lock.yaml")
	writeConfig(t, configPath, "apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources:\n  b: {marketplace: "+selected.URL+"}\nresources:\n  b: {include: [tools/skill/review]}\n")
	withWorkingDir(t, repo)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}

	writeConfig(t, configPath, "apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources:\n  a: {marketplace: "+resourceFree.URL+"}\n  b: {marketplace: "+selected.URL+"}\nresources:\n  b: {include: [tools/skill/review, tools/skill/second]}\n")
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("sync after adding an unrecorded registration: %v\n%s", err, output)
	}
	return readLockDocument(t, lockPath), resourceFree.URL, selected.URL
}

// spec: deployed-acquisition-locks/read-only-modes-leave-a-missing-resource-record-unwritten
func TestReadOnlyModesLeaveMissingMarketplaceResourceUnwritten(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	for _, args := range [][]string{
		{"sync", "--check"},
		{"sync", "--locked"},
		{"sync", "--offline"},
		{"doctor"},
	} {
		t.Run(strings.Join(args, "/"), func(t *testing.T) {
			fixture := newMissingMarketplaceResourceFixture(t)
			before, err := os.ReadFile(fixture.lockPath)
			if err != nil {
				t.Fatal(err)
			}
			requests := fixture.requests.Load()

			output, err := executeCommand(args...)
			if !strings.Contains(output, "v4.marketplace-lock-mismatch") {
				t.Fatalf("%v did not report v4.marketplace-lock-mismatch: %v\n%s", args, err, output)
			}
			after, readErr := os.ReadFile(fixture.lockPath)
			if readErr != nil || !bytes.Equal(after, before) {
				t.Fatalf("%v changed the lock: %v\nbefore:\n%s\nafter:\n%s", args, readErr, before, after)
			}
			if got := fixture.requests.Load(); got != requests {
				t.Fatalf("%v fetched the Marketplace endpoint: requests %d -> %d", args, requests, got)
			}
		})
	}
}

type missingMarketplaceResourceFixture struct {
	repoRoot   string
	configPath string
	lockPath   string
	requests   *atomic.Int32
}

func newMissingMarketplaceResourceFixture(t *testing.T) missingMarketplaceResourceFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	requests := &atomic.Int32{}
	server := newV4MarketplaceServerWithResources(t, "mp", []string{"review", "second"}, false, func() {
		requests.Add(1)
	}, nil)
	t.Cleanup(server.Close)

	repo := t.TempDir()
	configPath := filepath.Join(repo, ".agents", "config.yaml")
	lockPath := filepath.Join(repo, ".agents", "lock.yaml")
	writeMissingMarketplaceResourcesConfig(t, configPath, server.URL, []string{"tools/skill/review"})
	withWorkingDir(t, repo)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, output)
	}
	writeMissingMarketplaceResourcesConfig(t, configPath, server.URL, []string{"tools/skill/review", "tools/skill/second"})
	return missingMarketplaceResourceFixture{repoRoot: repo, configPath: configPath, lockPath: lockPath, requests: requests}
}

func writeMissingMarketplaceResourcesConfig(t *testing.T, configPath, endpoint string, resources []string) {
	t.Helper()
	writeConfig(t, configPath, "apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources:\n  hosted: {marketplace: "+endpoint+"}\nresources:\n  hosted: {include: ["+strings.Join(resources, ", ")+"]}\n")
}

func marketplaceLockResourceByName(t testing.TB, document lockfile.Document, name string) lockfile.MarketplaceResourceLock {
	t.Helper()
	resource, ok := marketplaceLockResource(document, name)
	if !ok {
		t.Fatalf("resource %q is missing from lock document: %#v", name, document.Marketplaces)
	}
	return resource
}

func marketplaceLockResource(document lockfile.Document, name string) (lockfile.MarketplaceResourceLock, bool) {
	for _, marketplace := range document.Marketplaces {
		for _, resource := range marketplace.Resources {
			if resource.Name == name {
				return resource, true
			}
		}
	}
	return lockfile.MarketplaceResourceLock{}, false
}

func marketplaceLockResourceByURL(t *testing.T, document lockfile.Document, endpoint, name string) lockfile.MarketplaceResourceLock {
	t.Helper()
	for _, marketplace := range document.Marketplaces {
		if marketplace.URL != endpoint {
			continue
		}
		for _, resource := range marketplace.Resources {
			if resource.Name == name {
				return resource
			}
		}
	}
	t.Fatalf("resource %q at %q is missing from lock %#v", name, endpoint, document.Marketplaces)
	return lockfile.MarketplaceResourceLock{}
}

// spec: deployed-acquisition-locks/selection-edit-reuses-organization-evidence
func TestTransientOrganizationMarketplaceLockSurvivesSelectionConfigEdits(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	requests, userPath, repoPath, ctx, opts := newTransientOrganizationMarketplaceResolveFixture(t)
	if result := pipeline.Resolve(ctx, opts); errors.Join(result.Errors...) != nil {
		t.Fatalf("initial resolve: %v", errors.Join(result.Errors...))
	}
	first := requests.Load()
	if first != 5 {
		t.Fatalf("initial resolve made %d Marketplace requests, want 5", first)
	}

	writeConfig(t, userPath, "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n# harmless selection-layer edit\n")
	writeConfig(t, repoPath, "apiVersion: agent-marketplace/v4\n")
	result := pipeline.Resolve(ctx, opts)
	if err := errors.Join(result.Errors...); err != nil {
		t.Fatalf("resolve after selection config edits: %v", err)
	}
	if got := requests.Load(); got != first {
		t.Fatalf("selection config edits changed Marketplace request count from %d to %d, want no new requests", first, got)
	}
}

// spec: deployed-acquisition-locks/harness-change-reacquires-organization-evidence
func TestTransientOrganizationMarketplaceLockReacquiresWhenTargetHarnessesChange(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	requests, userPath, _, ctx, opts := newTransientOrganizationMarketplaceResolveFixture(t)
	if result := pipeline.Resolve(ctx, opts); errors.Join(result.Errors...) != nil {
		t.Fatalf("initial resolve: %v", errors.Join(result.Errors...))
	}
	first := requests.Load()
	if first != 5 {
		t.Fatalf("initial resolve made %d Marketplace requests, want 5", first)
	}

	writeConfig(t, userPath, "apiVersion: agent-marketplace/v4\nharnesses: [factory, claude]\n")
	result := pipeline.Resolve(ctx, opts)
	if err := errors.Join(result.Errors...); err != nil {
		t.Fatalf("resolve after target harness change: %v", err)
	}
	if got := requests.Load(); got <= first {
		t.Fatalf("target harness change did not reacquire: Marketplace requests changed from %d to %d", first, got)
	}
}

func newTransientOrganizationMarketplaceResolveFixture(t *testing.T) (*atomic.Int32, string, string, context.Context, pipeline.ResolveOptions) {
	t.Helper()
	return newTransientOrganizationMarketplaceResolveFixtureWithHook(t, nil)
}

// onRequest runs inside each Marketplace request, before the response, so it
// can edit the user config while an acquisition is in flight.
func newTransientOrganizationMarketplaceResolveFixtureWithHook(t *testing.T, onRequest func(userPath string)) (*atomic.Int32, string, string, context.Context, pipeline.ResolveOptions) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	userPath := filepath.Join(home, ".agents", "config.yaml")
	var requests atomic.Int32
	server := newV4MarketplaceLockServerWithHook(t, func() {
		requests.Add(1)
		if onRequest != nil {
			onRequest(userPath)
		}
	})
	t.Cleanup(server.Close)

	authority := t.TempDir()
	orgPath := filepath.Join(authority, "config.yaml")
	writeFile(t, orgPath, `apiVersion: agent-marketplace/v4
sources:
  hosted: {marketplace: `+server.URL+`}
resources:
  hosted: {include: [tools/skill/review]}
`)
	writeConfig(t, userPath, "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	config.SetTestOrganizationConfigPath(t, orgPath)
	repo := t.TempDir()
	repoPath := filepath.Join(repo, ".agents", "config.yaml")
	opts := pipeline.ResolveOptions{
		Workspace: mustWorkspace(t, repo),
		EffectiveOpts: config.LoadEffectiveOptions{
			OrganizationPath: orgPath,
			GlobalPath:       userPath,
			RepoPath:         repoPath,
			LocalPath:        filepath.Join(repo, ".agents", "config.local.yaml"),
		},
		Loaders: pipeline.Loaders{
			Org:    config.LoadOrganizationConfig,
			Global: func() (*config.Config, error) { return config.LoadConfigFromPath(userPath) },
			Repo:   func() (*config.Config, error) { return nil, nil },
			Local:  func() (*config.LocalConfig, error) { return nil, nil },
		},
	}
	return &requests, userPath, repoPath, pipeline.WithTransientOrganizationMarketplaceLockCache(context.Background()), opts
}

func TestLockCheckDoesNotAcquireMissingOrganizationMarketplaceLock(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()
	authority := t.TempDir()
	orgPath := filepath.Join(authority, "config.yaml")
	writeFile(t, orgPath, `apiVersion: agent-marketplace/v4
sources:
  hosted: {marketplace: `+server.URL+`}
resources:
  hosted: {include: [tools/skill/review]}
`)
	config.SetTestOrganizationConfigPath(t, orgPath)
	writeConfig(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	withWorkingDir(t, t.TempDir())

	if output, err := executeCommand("lock", "--check"); err == nil {
		t.Fatalf("lock --check unexpectedly accepted a missing organization lock:\n%s", output)
	}
	if requests.Load() != 0 {
		t.Fatalf("lock --check made %d Marketplace requests", requests.Load())
	}
	if _, err := os.Lstat(filepath.Join(authority, "lock.yaml")); !os.IsNotExist(err) {
		t.Fatalf("lock --check created organization lock: %v", err)
	}
}

// spec: command-error-output/an-intentionally-absent-organization-lock-names-the-online-commands-that-verify-it
func TestReadOnlyCommandsExplainAbsentOrganizationMarketplaceLock(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()

	authority := t.TempDir()
	orgPath := filepath.Join(authority, "config.yaml")
	orgConfig := []byte(`apiVersion: agent-marketplace/v4
sources:
  hosted: {marketplace: ` + server.URL + `}
resources:
  hosted: {include: [tools/skill/review]}
`)
	writeFile(t, orgPath, string(orgConfig))
	config.SetTestOrganizationConfigPath(t, orgPath)
	writeConfig(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	repo := t.TempDir()
	withWorkingDir(t, repo)

	const wantHint = "This organization deploys no acquisition lock, so `--locked`, `--offline`, and `lock --check` cannot verify its Marketplace resources; run `agent-marketplace sync` or `agent-marketplace sync --check` while online to verify them."
	organizationLock := filepath.Join(authority, "lock.yaml")
	lockFiles := []string{
		organizationLock,
		filepath.Join(home, ".agents", "lock.yaml"),
		filepath.Join(repo, ".agents", "lock.yaml"),
		filepath.Join(repo, ".agents", "lock.local.yaml"),
	}
	for _, args := range [][]string{
		{"sync", "--locked"},
		{"sync", "--offline"},
		{"lock", "--check"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			configBefore, err := os.ReadFile(orgPath)
			if err != nil {
				t.Fatal(err)
			}
			stateRoot := filepath.Join(home, "state", "agent-marketplace")
			stateBefore := stateTreeSnapshot(t, stateRoot)
			requestsBefore := requests.Load()

			output, err := executeCommand(args...)
			if err == nil || !strings.Contains(output, "v4.marketplace-lock-required") {
				t.Fatalf("%v error = %v, want v4.marketplace-lock-required:\n%s", args, err, output)
			}
			var hint string
			for _, line := range strings.Split(output, "\n") {
				if strings.HasPrefix(line, "hint: ") {
					hint = strings.TrimPrefix(line, "hint: ")
					break
				}
			}
			if hint != wantHint {
				t.Fatalf("%v hint = %q, want %q\n%s", args, hint, wantHint, output)
			}
			if got := requests.Load(); got != requestsBefore {
				t.Fatalf("%v made %d Marketplace requests", args, got-requestsBefore)
			}
			if configAfter, readErr := os.ReadFile(orgPath); readErr != nil || !bytes.Equal(configAfter, configBefore) {
				t.Fatalf("%v changed organization config: %v", args, readErr)
			}
			for _, lockPath := range lockFiles {
				if _, statErr := os.Lstat(lockPath); !os.IsNotExist(statErr) {
					t.Fatalf("%v created a lock at %s: %v", args, lockPath, statErr)
				}
			}
			if stateAfter := stateTreeSnapshot(t, stateRoot); stateAfter != stateBefore {
				t.Fatalf("%v changed durable state:\nbefore:\n%s\nafter:\n%s", args, stateBefore, stateAfter)
			}
		})
	}
}

func TestSyncTransientOrganizationLockHonorsRevocationOverride(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	var coordinate string
	server := newV4MarketplaceLockServerWithRevision(t, nil, func(revision *store.AssessedResourceRevision) {
		coordinate = "mp/src/skill/review@" + string(revision.ContentDigest)
		revision.Revocation = &store.Revocation{Kind: store.RevocationRevision, TargetID: string(revision.ContentDigest), Reason: "test"}
	})
	defer server.Close()
	authority := t.TempDir()
	orgPath := filepath.Join(authority, "config.yaml")
	writeFile(t, orgPath, `apiVersion: agent-marketplace/v4
sources:
  hosted: {marketplace: `+server.URL+`}
resources:
  hosted: {include: [tools/skill/review]}
`)
	config.SetTestOrganizationConfigPath(t, orgPath)
	writeConfig(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	withWorkingDir(t, t.TempDir())

	if output, err := executeCommand("sync", "--allow-revoked", coordinate); err != nil {
		t.Fatalf("sync with exact revocation override: %v\n%s", err, output)
	}
	if _, err := os.Lstat(filepath.Join(authority, "lock.yaml")); !os.IsNotExist(err) {
		t.Fatalf("sync created organization lock: %v", err)
	}
}

func newV4MarketplaceLockServer(t testing.TB) *httptest.Server {
	return newV4MarketplaceLockServerWithHook(t, nil)
}

func newV4MarketplaceLockServerWithHook(t testing.TB, hook func()) *httptest.Server {
	return newV4MarketplaceLockServerWithRevision(t, hook, nil)
}

func newV4MarketplaceLockServerWithRevision(t testing.TB, hook func(), mutate func(*store.AssessedResourceRevision)) *httptest.Server {
	return newV4MarketplaceLockServerWithOptions(t, "mp", "review", hook, mutate)
}

func newV4MarketplaceLockServerWithIdentity(t testing.TB, instanceID, resourceName string) *httptest.Server {
	return newV4MarketplaceLockServerWithOptions(t, instanceID, resourceName, nil, nil)
}

func newV4MarketplaceLockServerWithOptions(t testing.TB, instanceID, resourceName string, hook func(), mutate func(*store.AssessedResourceRevision)) *httptest.Server {
	return newV4MarketplaceServer(t, instanceID, resourceName, false, hook, mutate)
}

// newV4MarketplaceServer serves one skill revision. selfCanonical makes the
// well-known document advertise the test server's own address, which endpoint
// installs require; the lock fixtures instead pin a fixed canonical URL.
func newV4MarketplaceServer(t testing.TB, instanceID, resourceName string, selfCanonical bool, hook func(), mutate func(*store.AssessedResourceRevision)) *httptest.Server {
	return newV4MarketplaceServerWithResources(t, instanceID, []string{resourceName}, selfCanonical, hook, mutate)
}

func newV4MarketplaceServerWithResources(t testing.TB, instanceID string, resourceNames []string, selfCanonical bool, hook func(), mutate func(*store.AssessedResourceRevision)) *httptest.Server {
	t.Helper()
	type servedResource struct {
		raw      []byte
		revision store.AssessedResourceRevision
	}
	resources := make(map[string]servedResource, len(resourceNames))
	for _, resourceName := range resourceNames {
		canonical, err := hccartifact.FromIR(ir.NewSkill(resourceName, "Review", "Review carefully.", nil, nil, ir.SourceRef{}))
		if err != nil {
			t.Fatal(err)
		}
		canonical.Manifest.RegistryID = "src"
		canonical.Manifest.RegistrySlug = "tools"
		raw, archiveDigest, err := hccartifact.Encode(canonical)
		if err != nil {
			t.Fatal(err)
		}
		revision := testAssessedMarketplaceRevision(t, store.ResourceRevision{
			Coordinate:    store.ResourceCoordinate{Marketplace: store.MarketplaceID(instanceID), Registry: "src", Kind: "skill", Name: resourceName},
			ContentDigest: store.RevisionDigest(canonical.Manifest.ContentDigest),
			ArchiveDigest: store.ArchiveDigest(archiveDigest),
		})
		if mutate != nil {
			mutate(&revision)
		}
		resources[resourceName] = servedResource{raw: raw, revision: revision}
	}
	registry := mpapi.PublicRegistry{ID: "src", Slug: "tools", Origins: []string{"https://example.com/tools.git"}, Ref: "main", Roots: []store.RegistryRoot{{Path: ".agents"}}, Acquisition: store.AcquisitionMirror, Listed: true}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hook != nil {
			hook()
		}
		switch {
		case r.URL.Path == "/.well-known/agent-marketplace.json":
			canonical := "https://example.com"
			if selfCanonical {
				canonical = "http://" + r.Host
			}
			_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown(instanceID, canonical))
		case r.URL.Path == "/api/v1/registries/tools" || r.URL.Path == "/api/v1/registries/src":
			_ = json.NewEncoder(w).Encode(registry)
		case strings.HasPrefix(r.URL.Path, "/api/v1/resources/tools/skill/") || strings.HasPrefix(r.URL.Path, "/api/v1/resources/src/skill/"):
			for name, resource := range resources {
				if strings.HasSuffix(r.URL.Path, "/"+name) || strings.Contains(r.URL.Path, "/"+name+"/") {
					_ = json.NewEncoder(w).Encode(resource.revision)
					return
				}
			}
			http.NotFound(w, r)
		case strings.HasPrefix(r.URL.Path, "/api/v1/archives/sha256/"):
			digest := "sha256:" + strings.TrimPrefix(r.URL.Path, "/api/v1/archives/sha256/")
			for _, resource := range resources {
				if digest != string(resource.revision.ArchiveDigest) {
					continue
				}
				placeholder, err := hccartifact.DerivePlaceholderArchive(resource.raw, digest)
				if err == nil {
					w.Header().Set("Content-Type", "application/vnd.agent-marketplace.artifact.v1.tar+gzip")
					_, _ = w.Write(placeholder)
					return
				}
			}
			http.NotFound(w, r)
		case strings.HasPrefix(r.URL.Path, "/api/v1/artifacts/"):
			for _, resource := range resources {
				archivePath := strings.Replace(string(resource.revision.ArchiveDigest), ":", "/", 1)
				if strings.HasSuffix(r.URL.Path, archivePath) {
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
}
