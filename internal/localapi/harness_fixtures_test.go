package localapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cachefs "github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/localapi/testsupport"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/session"
	"github.com/Adyen/agent-marketplace/internal/telemetry"
	tmcfg "github.com/Adyen/agent-marketplace/internal/telemetry/config"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

type discoveryFixtureFile struct {
	path    string
	exists  bool
	content string
}

func captureDiscoveryFixtureFile(t *testing.T, path string) discoveryFixtureFile {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return discoveryFixtureFile{path: path}
		}
		t.Fatalf("read protected discovery fixture file: %v", err)
	}
	return discoveryFixtureFile{path: path, exists: true, content: string(data)}
}

func waitForInspectionFinal(t *testing.T, api *API, events <-chan sessionEvent) {
	t.Helper()
	for {
		api.mu.Lock()
		final := api.current != nil && api.current.Stage == "final" && !api.current.DiscoveryLoading
		api.mu.Unlock()
		if final {
			return
		}
		nextEvent(t, events)
	}
}

func assertInspectionFilesUnchanged(t *testing.T, before []discoveryFixtureFile) {
	t.Helper()
	for _, original := range before {
		after := captureDiscoveryFixtureFile(t, original.path)
		if after.exists != original.exists || after.content != original.content {
			t.Fatalf("inspection changed protected file %s", original.path)
		}
	}
}

type releaseRoundTripFunc func(*http.Request) (*http.Response, error)

func (f releaseRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type work37InstalledFixture struct {
	home             string
	endpoint         config.MarketplaceEntry
	requests         atomic.Int64
	resource         *ir.Skill
	support          map[string][]byte
	contentDigest    string
	archiveDigest    string
	archivePath      string
	markerPath       string
	revisionPath     string
	stagePath        string
	orgConfigPath    string
	cacheRoot        string
	cacheEntries     []string
	protected        []discoveryFixtureFile
	baselineRequests int64
}

func setupWork37InstalledFixture(t *testing.T, home string, bootstrap map[string]string, withSupport bool) *work37InstalledFixture {
	t.Helper()
	resource := ir.NewSkill("review", "Review code", "# Installed review\n", []string{"user"}, nil, ir.SourceRef{})
	support := map[string][]byte{}
	canonicalSupport := map[string]hccartifact.SupportFile{}
	if withSupport {
		resource.SupportFiles = []string{"notes.md", "scripts/helper.sh"}
		support["notes.md"] = []byte("# Supporting review\n")
		support["scripts/helper.sh"] = []byte("printf \"review\"\n")
		canonicalSupport["notes.md"] = hccartifact.SupportFile{Data: support["notes.md"]}
		canonicalSupport["scripts/helper.sh"] = hccartifact.SupportFile{Data: support["scripts/helper.sh"], Executable: true}
	}
	canonical, err := hccartifact.FromIR(resource)
	if err != nil {
		t.Fatalf("FromIR installed fixture: %v", err)
	}
	canonical.Manifest.RegistryID = "src"
	canonical.Manifest.RegistrySlug = "source"
	canonical.Manifest.Revision = canonical.Manifest.ContentDigest
	canonical.Manifest.Provenance = hccartifact.CanonicalProvenance{
		RegistryURL: "https://git.example/repo.git",
		Ref:         "main",
		Path:        ".agents",
		Generator:   "test",
	}
	canonical.Manifest.SupportedSchemas = []string{hccartifact.CanonicalArtifactSchemaV1}
	canonical.Support = canonicalSupport
	if !withSupport {
		canonical.Assets = map[string][]byte{"logo.png": []byte("\x89PNG\r\n\x1a\nfake-image")}
	}
	raw, archiveDigest, err := hccartifact.Encode(canonical)
	if err != nil {
		t.Fatalf("Encode installed fixture: %v", err)
	}
	contentDigest := canonical.Manifest.ContentDigest
	coordinate := store.ResourceCoordinate{Marketplace: store.MarketplaceID("mp"), Registry: store.RegistryID("src"), Kind: "skill", Name: "review"}
	content := store.RevisionDigest(contentDigest)
	archive := store.ArchiveDigest(archiveDigest)
	assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate:               coordinate,
		ContentDigest:            content,
		AnalyzerVersion:          "gui-test",
		PolicyDigest:             store.PolicyDigest("sha256:" + strings.Repeat("c", 64)),
		Decision:                 store.AssessmentDecisionAllow,
		InspectionManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("d", 64)),
		AssessedAt:               time.Unix(1, 0).UTC(),
	})
	if err != nil {
		t.Fatalf("FinalizeResourceAssessment: %v", err)
	}
	revision := store.AssessedResourceRevision{
		ResourceRevision: store.ResourceRevision{Coordinate: coordinate, ContentDigest: content, ArchiveDigest: archive},
		Assessment:       assessment,
		Occurrence: store.ResourceOccurrence{
			Coordinate: coordinate, ContentDigest: content, Commit: strings.Repeat("a", 40),
			ManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("b", 64)),
		},
	}
	fixture := &work37InstalledFixture{home: home, resource: resource, support: support, contentDigest: contentDigest, archiveDigest: archiveDigest, cacheRoot: cachefs.CacheDir()}
	var server *httptest.Server
	revisionPath := "/api/v1/resources/src/skill/review/revisions/" + contentDigest
	artifactPath := "/api/v1/artifacts/sha256/" + strings.TrimPrefix(archiveDigest, "sha256:")
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.requests.Add(1)
		switch r.URL.Path {
		case "/.well-known/agent-marketplace.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("mp", server.URL))
		case revisionPath:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(revision)
		case artifactPath:
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(raw)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	fixture.endpoint = config.MarketplaceEntry{URL: server.URL, InstanceID: "mp", Alias: "mp"}

	cache := marketplace.DefaultCache()
	fixture.archivePath, err = cache.WriteArtifact(archiveDigest, raw)
	if err != nil {
		t.Fatalf("seed cached artifact: %v", err)
	}
	if err := cache.MarkArtifactVerified(archiveDigest); err != nil {
		t.Fatalf("mark cached artifact verified: %v", err)
	}
	fixture.markerPath = filepath.Join(filepath.Dir(fixture.archivePath), "verified.marker")
	fixture.revisionPath, err = cache.WriteResourceRevision(server.URL, "src", "skill", "review", contentDigest, revision)
	if err != nil {
		t.Fatalf("seed cached resource revision: %v", err)
	}
	fixture.stagePath = cache.MirrorResourceDir(archiveDigest)
	if err := marketplace.DefaultDiscoveryCache().Store(marketplace.DiscoveryOutcome{
		Endpoint: fixture.endpoint, Items: []mpapi.ResourceListItem{}, Total: 0, ObservedAt: time.Now(),
	}, "", "", marketplace.DiscoveryPageLimit); err != nil {
		t.Fatalf("seed fresh empty Work37 discovery page: %v", err)
	}

	fixture.orgConfigPath = filepath.Join(t.TempDir(), "config.yaml")
	organization := "apiVersion: agent-marketplace/v4\nharnesses: [devin]\n"
	writeFile(t, fixture.orgConfigPath, organization)
	config.SetTestOrganizationConfigPath(t, fixture.orgConfigPath)
	if err := config.ValidateOrganizationTrustUnit(fixture.orgConfigPath, true, true); err != nil {
		t.Fatalf("validate trusted Work37 organization config: %v", err)
	}
	userConfig := "apiVersion: agent-marketplace/v4\nharnesses: [devin]\nsources:\n  mp: {marketplace: " + server.URL + "}\nresources:\n  mp:\n    include:\n      - source/skill/review: {revision: " + contentDigest + "}\n"
	userConfigPath := filepath.Join(home, ".agents", "config.yaml")
	writeFile(t, userConfigPath, userConfig)
	lockPaths, err := config.ResolveConfigLockPathsTolerateMissing(userConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	lockData, err := lockfile.Encode(lockfile.Document{
		APIVersion: lockfile.APIVersionV2,
		Scope:      lockfile.ScopeUser,
		Marketplaces: []lockfile.MarketplaceLock{{
			URL:        server.URL,
			InstanceID: "mp",
			RegistryBindings: []lockfile.MarketplaceRegistryBinding{{
				Name: "source", RegistryID: "src",
			}},
			Resources: []lockfile.MarketplaceResourceLock{{
				RegistryName:  "source",
				RegistryID:    "src",
				Kind:          "skill",
				Name:          "review",
				Revision:      contentDigest,
				ContentDigest: lockfile.Digest(contentDigest),
				ArchiveDigest: lockfile.Digest(archiveDigest),
				Acquisition:   lockfile.MarketplaceAcquisitionMirror,
			}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, lockPaths.CanonicalLock, string(lockData))
	if bootstrap != nil {
		bootstrap["orgConfig"] = fixture.orgConfigPath
		bootstrap["marketplaceEndpoint"] = server.URL
	}
	return fixture
}

func captureWork37InstalledProtected(t *testing.T, home string, fixture *work37InstalledFixture, row session.Row) []discoveryFixtureFile {
	t.Helper()
	if !filepath.IsAbs(fixture.cacheRoot) {
		t.Fatalf("Work37 cache root is not absolute: %q", fixture.cacheRoot)
	}
	cacheRelative, err := filepath.Rel(home, fixture.cacheRoot)
	if err != nil || cacheRelative == ".." || strings.HasPrefix(cacheRelative, ".."+string(filepath.Separator)) || filepath.IsAbs(cacheRelative) {
		t.Fatalf("Work37 cache root escapes fixture home: root=%q relative=%q err=%v", fixture.cacheRoot, cacheRelative, err)
	}
	userConfigPath := filepath.Join(home, ".agents", "config.yaml")
	userLocks, err := config.ResolveConfigLockPathsTolerateMissing(userConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	orgLocks, err := config.ResolveConfigLockPathsTolerateMissing(fixture.orgConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{
		userConfigPath,
		fixture.orgConfigPath,
		userLocks.CanonicalLock,
		orgLocks.CanonicalLock,
		filepath.Join(home, ".devin", "skills", "review", "SKILL.md"),
		fixture.archivePath,
		fixture.markerPath,
		fixture.revisionPath,
	}
	if row.Artifact.Path == fixture.stagePath {
		paths = append(paths, filepath.Join(fixture.stagePath, "SKILL.md"))
		for path := range fixture.support {
			paths = append(paths, filepath.Join(fixture.stagePath, filepath.FromSlash(path)))
		}
	}
	protected := make([]discoveryFixtureFile, 0, len(paths))
	for _, path := range paths {
		protected = append(protected, captureDiscoveryFixtureFile(t, path))
	}
	cacheEntries, cacheFiles := captureWork37Cache(t, fixture.cacheRoot)
	if len(cacheEntries) == 0 || len(cacheFiles) == 0 {
		t.Fatal("Work37 cache baseline did not contain seeded entries and files")
	}
	fixture.cacheEntries = cacheEntries
	protected = append(protected, cacheFiles...)
	return protected
}

func captureWork37Cache(t *testing.T, root string) ([]string, []discoveryFixtureFile) {
	t.Helper()
	var entries []string
	var files []discoveryFixtureFile
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relativePath, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if relativePath == "." {
			return nil
		}
		relativePath = filepath.ToSlash(relativePath)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			entries = append(entries, "symlink:"+relativePath)
		case info.IsDir():
			entries = append(entries, "directory:"+relativePath)
		case info.Mode().IsRegular():
			entries = append(entries, "file:"+relativePath)
			files = append(files, captureDiscoveryFixtureFile(t, path))
		default:
			entries = append(entries, "special:"+relativePath)
		}
		return nil
	}); err != nil {
		t.Fatalf("capture Work37 cache entry paths: %v", err)
	}
	sort.Strings(entries)
	return entries, files
}

func assertWork37CacheTreeUnchanged(t *testing.T, fixture *work37InstalledFixture) {
	t.Helper()
	entries, _ := captureWork37Cache(t, fixture.cacheRoot)
	if !slices.Equal(fixture.cacheEntries, entries) {
		t.Fatalf("Work37 cache entry set changed: before=%d after=%d", len(fixture.cacheEntries), len(entries))
	}
}

func assertWork39ProtectedFilesUnchangedExcept(t *testing.T, files []work39ProtectedFile, exceptions ...string) {
	t.Helper()
	ignored := make(map[string]struct{}, len(exceptions))
	for _, path := range exceptions {
		ignored[path] = struct{}{}
	}
	for _, before := range files {
		if _, skip := ignored[before.path]; skip {
			continue
		}
		info, err := os.Lstat(before.path)
		if os.IsNotExist(err) {
			if before.exists {
				t.Fatalf("Work39 protected file %s disappeared", filepath.Base(before.path))
			}
			continue
		}
		if err != nil {
			t.Fatalf("stat Work39 protected file %s: %v", filepath.Base(before.path), err)
		}
		if !before.exists || info.Mode().Perm() != before.mode {
			t.Fatalf("Work39 protected file %s existence/mode changed", filepath.Base(before.path))
		}
		after, err := os.ReadFile(before.path)
		if err != nil {
			t.Fatalf("read Work39 protected file %s: %v", filepath.Base(before.path), err)
		}
		if !bytes.Equal(before.data, after) {
			t.Fatalf("Work39 protected file %s bytes changed", filepath.Base(before.path))
		}
	}
}

type work40DirectoryMode string

const (
	work40RootOwned         work40DirectoryMode = "root-owned"
	work40SourceIncluded    work40DirectoryMode = "source-included"
	work40SelectionIncluded work40DirectoryMode = "selection-included"
)

type work40ProtectedFile struct {
	path   string
	exists bool
	mode   os.FileMode
	data   []byte
}

type work40DirectoryFixture struct {
	home                  string
	repo                  string
	mode                  work40DirectoryMode
	userConfigPath        string
	userConfigBytes       []byte
	userFragmentPath      string
	userLockPath          string
	orgConfigPath         string
	orgLockPath           string
	registryDir           string
	reviewSourcePath      string
	nextSourcePath        string
	reviewMaterialized    string
	nextMaterialized      string
	unrelatedMaterialized string
	protected             []work40ProtectedFile
}

func writeWork40File(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal("create private Work40 fixture parent")
	}
	if err := os.WriteFile(path, []byte(data), 0o640); err != nil {
		t.Fatal("write private Work40 fixture file")
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal("set private Work40 fixture mode")
	}
}

func setupWork40DirectoryFixture(t *testing.T, home, repo string, bootstrap map[string]string, mode work40DirectoryMode) *work40DirectoryFixture {
	t.Helper()
	if mode != work40RootOwned && mode != work40SourceIncluded && mode != work40SelectionIncluded {
		t.Fatal("unsupported Work40 directory fixture mode")
	}
	registryDir := t.TempDir()
	reviewBody := "---\nname: review\ndescription: Review code\n---\n# Review code\n"
	nextBody := "---\nname: next\ndescription: Next code\n---\n# Next code\n"
	reviewSourcePath := filepath.Join(registryDir, "review", "SKILL.md")
	nextSourcePath := filepath.Join(registryDir, "next", "SKILL.md")
	writeWork40File(t, reviewSourcePath, reviewBody)
	writeWork40File(t, nextSourcePath, nextBody)

	userConfigPath := filepath.Join(home, ".agents", "config.yaml")
	userFragmentPath := filepath.Join(home, ".agents", "fragment.yaml")
	var userConfig, userFragment string
	switch mode {
	case work40RootOwned:
		userConfig = "apiVersion: agent-marketplace/v4\ninclude: fragment.yaml\nharnesses: [devin]\nsources:\n  local: {directory: " + filepath.ToSlash(registryDir) + "}\nresources:\n  local:\n    all: true\n    exclude: [skill/review]\n"
		userFragment = "apiVersion: agent-marketplace/v4\nharnesses: [devin]\n"
	case work40SourceIncluded:
		userConfig = "apiVersion: agent-marketplace/v4\ninclude: fragment.yaml\nharnesses: [devin]\nresources:\n  local: {all: true}\n"
		userFragment = "apiVersion: agent-marketplace/v4\nsources:\n  local: {directory: " + filepath.ToSlash(registryDir) + "}\n"
	case work40SelectionIncluded:
		userConfig = "apiVersion: agent-marketplace/v4\ninclude: fragment.yaml\nharnesses: [devin]\nsources:\n  local: {directory: " + filepath.ToSlash(registryDir) + "}\n"
		userFragment = "apiVersion: agent-marketplace/v4\nresources:\n  local: {include: [skill/review]}\n"
	}
	writeWork40File(t, userConfigPath, userConfig)
	writeWork40File(t, userFragmentPath, userFragment)

	orgConfigPath := filepath.Join(t.TempDir(), "config.yaml")
	writeWork40File(t, orgConfigPath, "apiVersion: agent-marketplace/v4\nharnesses: [devin]\n")
	config.SetTestOrganizationConfigPath(t, orgConfigPath)
	if err := config.ValidateOrganizationTrustUnit(orgConfigPath, true, true); err != nil {
		t.Fatal("validate private Work40 organization fixture")
	}
	userLockPaths, err := config.ResolveConfigLockPathsTolerateMissing(userConfigPath)
	if err != nil {
		t.Fatal("resolve private Work40 user lock path")
	}
	orgLockPaths, err := config.ResolveConfigLockPathsTolerateMissing(orgConfigPath)
	if err != nil {
		t.Fatalf("resolve private Work40 organization lock path: %v", err)
	}
	fixture := &work40DirectoryFixture{
		home: home, repo: repo, mode: mode,
		userConfigPath: userConfigPath, userConfigBytes: []byte(userConfig), userFragmentPath: userFragmentPath, userLockPath: userLockPaths.CanonicalLock,
		orgConfigPath: orgConfigPath, orgLockPath: orgLockPaths.CanonicalLock,
		registryDir: registryDir, reviewSourcePath: reviewSourcePath, nextSourcePath: nextSourcePath,
		reviewMaterialized:    filepath.Join(home, ".config", "devin", "skills", "review", "SKILL.md"),
		nextMaterialized:      filepath.Join(home, ".config", "devin", "skills", "next", "SKILL.md"),
		unrelatedMaterialized: filepath.Join(home, ".config", "devin", "skills", "work40-protected", "SKILL.md"),
	}
	writeWork40File(t, fixture.unrelatedMaterialized, "work40 protected materialized bytes\n")
	fixture.protected = captureWork40ProtectedFiles(t, fixture)
	if bootstrap != nil {
		bootstrap["orgConfig"] = orgConfigPath
		bootstrap["work40Mode"] = string(mode)
		bootstrap["work40UserConfig"] = userConfigPath
		bootstrap["work40UserFragment"] = userFragmentPath
		bootstrap["work40UserLock"] = fixture.userLockPath
		bootstrap["work40OrgConfig"] = orgConfigPath
		bootstrap["work40OrgLock"] = fixture.orgLockPath
		bootstrap["work40Directory"] = registryDir
		bootstrap["work40ReviewSource"] = reviewSourcePath
		bootstrap["work40NextSource"] = nextSourcePath
		bootstrap["work40ReviewMaterialized"] = fixture.reviewMaterialized
		bootstrap["work40NextMaterialized"] = fixture.nextMaterialized
		bootstrap["work40UnrelatedMaterialized"] = fixture.unrelatedMaterialized
	}
	return fixture
}

func work40ProtectedPaths(fixture *work40DirectoryFixture) []string {
	return []string{
		fixture.userConfigPath, fixture.userFragmentPath, fixture.userLockPath,
		fixture.orgConfigPath, fixture.orgLockPath,
		fixture.reviewSourcePath, fixture.nextSourcePath,
		fixture.reviewMaterialized, fixture.nextMaterialized, fixture.unrelatedMaterialized,
		filepath.Join(fixture.home, ".agents", "config.local.yaml"),
		filepath.Join(fixture.repo, ".agents", "config.yaml"),
		filepath.Join(fixture.repo, ".agents", "config.local.yaml"),
	}
}

func captureWork40ProtectedFiles(t *testing.T, fixture *work40DirectoryFixture) []work40ProtectedFile {
	t.Helper()
	paths := work40ProtectedPaths(fixture)
	files := make([]work40ProtectedFile, 0, len(paths))
	for _, path := range paths {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			files = append(files, work40ProtectedFile{path: path})
			continue
		}
		if err != nil {
			t.Fatal("capture protected Work40 file")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal("read protected Work40 file")
		}
		files = append(files, work40ProtectedFile{path: path, exists: true, mode: info.Mode().Perm(), data: data})
	}
	return files
}

func assertWork40ProtectedFilesUnchanged(t *testing.T, before []work40ProtectedFile, exceptions ...string) {
	t.Helper()
	ignored := make(map[string]struct{}, len(exceptions))
	for _, path := range exceptions {
		ignored[path] = struct{}{}
	}
	for _, previous := range before {
		if _, skip := ignored[previous.path]; skip {
			continue
		}
		info, err := os.Lstat(previous.path)
		if os.IsNotExist(err) {
			if previous.exists {
				t.Fatalf("protected Work40 file %s disappeared", filepath.Base(previous.path))
			}
			continue
		}
		if err != nil {
			t.Fatalf("stat protected Work40 file %s", filepath.Base(previous.path))
		}
		if !previous.exists || info.Mode().Perm() != previous.mode {
			t.Fatalf("protected Work40 file %s existence/mode changed", filepath.Base(previous.path))
		}
		after, err := os.ReadFile(previous.path)
		if err != nil || !bytes.Equal(previous.data, after) {
			t.Fatalf("protected Work40 file %s bytes changed", filepath.Base(previous.path))
		}
	}
}

func work40UserRootMode(t *testing.T, fixture *work40DirectoryFixture, before []work40ProtectedFile) {
	t.Helper()
	for _, file := range before {
		if file.path != fixture.userConfigPath {
			continue
		}
		info, err := os.Stat(fixture.userConfigPath)
		if err != nil || info.Mode().Perm() != file.mode {
			t.Fatal("Work40 user root mode changed")
		}
		return
	}
	t.Fatal("Work40 baseline did not include the user root")
}

func newLocalTelemetryCollector(t *testing.T) *testsupport.Collector {
	t.Helper()
	collector := testsupport.NewCollector()
	t.Cleanup(collector.Close)
	return collector
}

func sendTelemetryRequest(t *testing.T, api *API, method, target, body string, credential, origin bool) (int, []byte) {
	t.Helper()
	var input io.Reader
	if body != "" {
		input = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, input)
	if credential {
		req.Header.Set(tokenHeader, api.Credential())
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if origin {
		req.Header.Set("Origin", "https://foreign.example")
	}
	recorder := httptest.NewRecorder()
	api.Handler().ServeHTTP(recorder, req)
	return recorder.Code, recorder.Body.Bytes()
}

type localTelemetryHarness struct {
	collector      *testsupport.Collector
	runtime        *telemetry.Telemetry
	state          telemetry.TelemetryState
	commandContext context.Context
	rootSpan       telemetry.Span
	startedAt      time.Time
	capturePath    string
	privateValues  []string
}

func newLocalTelemetryHarness(t *testing.T, home, level, capturePath string) (context.Context, *localTelemetryHarness, error) {
	t.Helper()
	if level != tmcfg.LevelOff && level != tmcfg.LevelBasic && level != tmcfg.LevelDetailed {
		return nil, nil, errors.New("unsupported telemetry test mode")
	}
	for _, key := range []string{telemetry.EnvEndpoint, telemetry.EnvLevel, telemetry.EnvCommunityReporting} {
		t.Setenv(key, "")
	}
	collector := newLocalTelemetryCollector(t)
	path := filepath.Join(home, ".agents", "config.yaml")
	current, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	body := string(current)
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	body += "telemetry:\n  level: " + level + "\n  endpoint: " + collector.URL() + "\n  community_reporting: false\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		return nil, nil, err
	}
	startedAt := time.Now()
	state, err := telemetry.LoadAndResolve(context.Background())
	if err != nil {
		return nil, nil, err
	}
	harness := &localTelemetryHarness{collector: collector, state: state, startedAt: startedAt, capturePath: capturePath}
	ctx := context.Background()
	if state.EffectiveLevel == tmcfg.LevelBasic || state.EffectiveLevel == tmcfg.LevelDetailed {
		harness.runtime, err = telemetry.New(ctx, state, slog.New(slog.NewTextHandler(io.Discard, nil)), telemetry.WithVersion("dev"))
		if err != nil {
			return nil, nil, err
		}
		if state.EffectiveLevel == tmcfg.LevelDetailed {
			ctx, harness.rootSpan = harness.runtime.StartSpan(ctx, "agent_marketplace.command", map[string]string{
				string(tmcfg.ResourceAttrCommandName): "gui",
				"command.surface":                     "gui",
			})
		}
		ctx = telemetry.NewContext(ctx, harness.runtime, "gui", startedAt, state.HarnessesString(), state.Managed, harness.rootSpan, false)
		harness.commandContext = ctx
	}
	return ctx, harness, nil
}

func (h *localTelemetryHarness) finish(t *testing.T) {
	t.Helper()
	if h.runtime != nil {
		h.rootSpan.End()
		attributes := map[string]string{
			string(tmcfg.ResourceAttrCommandName): "gui",
			string(tmcfg.ResourceAttrHarnesses):   h.state.HarnessesString(),
			string(tmcfg.ResourceAttrManaged):     strconv.FormatBool(h.state.Managed),
			string(tmcfg.ResourceAttrOutcomeCode): "success",
		}
		h.runtime.CommandCounter().Add(h.commandContext, 1, attributes)
		h.runtime.CommandDuration().Record(h.commandContext, time.Since(h.startedAt).Milliseconds(), attributes)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		if err := h.runtime.Shutdown(shutdownCtx); err != nil {
			t.Error("test telemetry shutdown failed")
		}
	}
	if len(h.privateValues) > 0 && h.collector.ContainsPrivate(h.privateValues...) {
		t.Error("raw in-memory OTLP packets contained private Work41 fixture context")
	}
	if h.capturePath != "" {
		if err := h.collector.WriteCapture(h.capturePath); err != nil {
			t.Error("write sanitized telemetry capture")
		}
	}
}
