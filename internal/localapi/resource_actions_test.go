package localapi

import (
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type work39InitialMode string

const (
	work39ModeAvailable     work39InitialMode = "available"
	work39ModeUserInstalled work39InitialMode = "user-installed"
	work39ModeOrgOptional   work39InitialMode = "org-optional"
)

type work39MarketplaceFixture struct {
	home                  string
	repo                  string
	userConfigPath        string
	userLockPath          string
	orgConfigPath         string
	orgLockPath           string
	materializedPath      string
	unrelatedMaterialized string
	endpoint              config.MarketplaceEntry
	contentDigest         string
	archiveDigest         string
	requests              atomic.Int64
	holdRegistry          atomic.Bool
	registryStarted       chan struct{}
	registryStartedOnce   sync.Once
	protected             []work39ProtectedFile
	publicationMu         sync.RWMutex
	publications          map[string]*work39MarketplacePublication
	latestPublication     *work39MarketplacePublication
}

type work39MarketplacePublication struct {
	contentDigest string
	archiveDigest string
	rawArtifact   []byte
	item          mpapi.ResourceListItem
	revision      store.AssessedResourceRevision
}

func newWork39MarketplacePublication(t *testing.T, body string, risk bool) *work39MarketplacePublication {
	t.Helper()
	resource := ir.NewSkill("review", "Review code", body, []string{"user"}, nil, ir.SourceRef{})
	canonical, err := hccartifact.FromIR(resource)
	if err != nil {
		t.Fatalf("build canonical Work39 resource: %v", err)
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
	rawArtifact, archiveDigest, err := hccartifact.Encode(canonical)
	if err != nil {
		t.Fatalf("encode canonical Work39 resource: %v", err)
	}
	contentDigest := canonical.Manifest.ContentDigest
	coordinate := store.ResourceCoordinate{Marketplace: store.MarketplaceID("mp"), Registry: store.RegistryID("src"), Kind: "skill", Name: "review"}
	decision := store.AssessmentDecisionAllow
	findings := []store.Finding(nil)
	if risk {
		decision = store.AssessmentDecisionWarn
		findings = []store.Finding{{Code: "fixture-risk", Severity: "warning", Policy: "warn", Message: "Fixture content requires explicit acknowledgement"}}
	}
	assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate:               coordinate,
		ContentDigest:            store.RevisionDigest(contentDigest),
		AnalyzerVersion:          "gui-test",
		PolicyDigest:             store.PolicyDigest("sha256:" + strings.Repeat("c", 64)),
		Decision:                 decision,
		InspectionManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("d", 64)),
		AssessedAt:               time.Unix(1, 0).UTC(),
		Findings:                 findings,
	})
	if err != nil {
		t.Fatalf("finalize Work39 assessment: %v", err)
	}
	return &work39MarketplacePublication{
		contentDigest: contentDigest,
		archiveDigest: archiveDigest,
		rawArtifact:   rawArtifact,
		item: mpapi.ResourceListItem{
			RegistryID: "src", RegistrySlug: "source", Kind: "skill", Name: "review",
			Revision: contentDigest, ContentDigest: contentDigest, Availability: mpapi.AvailabilityAvailable,
			Description: "Review code",
		},
		revision: store.AssessedResourceRevision{
			ResourceRevision: store.ResourceRevision{
				Coordinate: coordinate, ContentDigest: store.RevisionDigest(contentDigest), ArchiveDigest: store.ArchiveDigest(archiveDigest),
			},
			Assessment: assessment,
			Occurrence: store.ResourceOccurrence{
				Coordinate: coordinate, ContentDigest: store.RevisionDigest(contentDigest), Commit: strings.Repeat("a", 40),
				ManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("b", 64)),
			},
		},
	}
}

func (fixture *work39MarketplaceFixture) publishUpdatedRevision(t *testing.T, body string) {
	t.Helper()
	publication := newWork39MarketplacePublication(t, body, false)
	fixture.publicationMu.Lock()
	defer fixture.publicationMu.Unlock()
	fixture.publications[publication.contentDigest] = publication
	fixture.latestPublication = publication
}

func (fixture *work39MarketplaceFixture) marketplacePublication(digest string) *work39MarketplacePublication {
	fixture.publicationMu.RLock()
	defer fixture.publicationMu.RUnlock()
	return fixture.publications[digest]
}

func setupWork39MarketplaceFixture(t *testing.T, home, repo string, bootstrap map[string]string, mode work39InitialMode, required, risk bool) *work39MarketplaceFixture {
	t.Helper()
	if mode != work39ModeAvailable && mode != work39ModeUserInstalled && mode != work39ModeOrgOptional {
		t.Fatalf("unsupported Work39 initial mode %q", mode)
	}

	publication := newWork39MarketplacePublication(t, "# Review code\n", risk)
	contentDigest := publication.contentDigest
	archiveDigest := publication.archiveDigest
	fixture := &work39MarketplaceFixture{
		home: home, repo: repo, contentDigest: contentDigest, archiveDigest: archiveDigest,
		userConfigPath:        filepath.Join(home, ".agents", "config.yaml"),
		materializedPath:      filepath.Join(home, ".config", "devin", "skills", "review", "SKILL.md"),
		unrelatedMaterialized: filepath.Join(home, ".config", "devin", "skills", "work39-protected", "SKILL.md"),
		registryStarted:       make(chan struct{}),
		publications:          map[string]*work39MarketplacePublication{contentDigest: publication},
		latestPublication:     publication,
	}
	registry := mpapi.PublicRegistry{
		ID: store.RegistryID("src"), Slug: "source", Origins: []string{"https://git.example/repo.git"}, Ref: "main",
		Roots: []store.RegistryRoot{{Path: ".agents"}}, Acquisition: store.AcquisitionMirror, Listed: true,
	}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.requests.Add(1)
		if strings.HasPrefix(r.URL.Path, "/api/v1/resources/src/skill/review/revisions/") ||
			strings.HasPrefix(r.URL.Path, "/api/v1/resources/source/skill/review/revisions/") {
			digest := strings.TrimPrefix(r.URL.Path, "/api/v1/resources/")
			digest = strings.TrimPrefix(digest, "src/skill/review/revisions/")
			digest = strings.TrimPrefix(digest, "source/skill/review/revisions/")
			published := fixture.marketplacePublication(digest)
			if published == nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(published.revision)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/artifacts/sha256/") {
			digest := "sha256:" + strings.TrimPrefix(r.URL.Path, "/api/v1/artifacts/sha256/")
			published := fixture.marketplacePublicationForArchive(digest)
			if published == nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(published.rawArtifact)
			return
		}
		switch r.URL.Path {
		case "/.well-known/agent-marketplace.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("mp", server.URL))
		case "/api/v1/registries/src", "/api/v1/registries/source":
			if fixture.holdRegistry.Load() {
				fixture.registryStartedOnce.Do(func() { close(fixture.registryStarted) })
				<-r.Context().Done()
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(registry)
		case "/api/v1/resources/src/skill/review", "/api/v1/resources/source/skill/review":
			publication := fixture.latestMarketplacePublication()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(publication.revision)
		case "/api/v1/search":
			publication := fixture.latestMarketplacePublication()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(marketplace.SearchResponse{Items: []mpapi.ResourceListItem{publication.item}, Total: 1, Offset: 0, Limit: marketplace.DiscoveryPageLimit})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	fixture.endpoint = config.MarketplaceEntry{URL: server.URL, InstanceID: "mp", Alias: "mp"}

	cache := marketplace.DefaultCache()
	if _, err := cache.WriteArtifact(archiveDigest, publication.rawArtifact); err != nil {
		t.Fatalf("seed Work39 verified artifact: %v", err)
	}
	if err := cache.MarkArtifactVerified(archiveDigest); err != nil {
		t.Fatalf("seed Work39 verified marker: %v", err)
	}
	if _, err := cache.WriteResourceRevision(server.URL, "src", "skill", "review", contentDigest, publication.revision); err != nil {
		t.Fatalf("seed Work39 assessed resource revision: %v", err)
	}
	if err := marketplace.DefaultDiscoveryCache().Store(marketplace.DiscoveryOutcome{
		Endpoint: fixture.endpoint, Items: []mpapi.ResourceListItem{publication.item}, Total: 1, ObservedAt: time.Now(),
	}, "", "", marketplace.DiscoveryPageLimit); err != nil {
		t.Fatalf("seed Work39 empty-query discovery page: %v", err)
	}

	orgPath := filepath.Join(t.TempDir(), "config.yaml")
	orgConfig := "apiVersion: agent-marketplace/v4\nharnesses: [devin]\n"
	if mode == work39ModeOrgOptional {
		orgConfig += "sources:\n  mp: {marketplace: " + server.URL + "}\nresources:\n  mp:\n"
		if required {
			orgConfig += "    required: true\n"
		}
		orgConfig += "    include:\n      - source/skill/review: {revision: " + contentDigest + "}\n"
	}
	writeFile(t, orgPath, orgConfig)
	config.SetTestOrganizationConfigPath(t, orgPath)
	if err := config.ValidateOrganizationTrustUnit(orgPath, true, true); err != nil {
		t.Fatalf("validate Work39 organization config: %v", err)
	}
	fixture.orgConfigPath = orgPath
	orgLockPaths, err := config.ResolveConfigLockPathsTolerateMissing(orgPath)
	if err != nil {
		t.Fatal(err)
	}
	fixture.orgLockPath = orgLockPaths.CanonicalLock

	userConfig := "apiVersion: agent-marketplace/v4\nharnesses: [devin]\n"
	if mode == work39ModeAvailable {
		userConfig += "sources:\n  mp: {marketplace: " + server.URL + "}\n"
	}
	if mode == work39ModeUserInstalled {
		userConfig += "sources:\n  mp: {marketplace: " + server.URL + "}\nresources:\n  mp:\n    include:\n      - source/skill/review: {revision: " + contentDigest + "}\n"
	}
	writeFile(t, fixture.userConfigPath, userConfig)
	userLockPaths, err := config.ResolveConfigLockPathsTolerateMissing(fixture.userConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	fixture.userLockPath = userLockPaths.CanonicalLock

	if mode == work39ModeAvailable || mode == work39ModeUserInstalled {
		userResources := []lockfile.MarketplaceResourceLock(nil)
		bindings := []lockfile.MarketplaceRegistryBinding(nil)
		if mode == work39ModeUserInstalled {
			bindings = []lockfile.MarketplaceRegistryBinding{{Name: "source", RegistryID: "src"}}
			userResources = []lockfile.MarketplaceResourceLock{{
				RegistryName: "source", RegistryID: "src", Kind: "skill", Name: "review", Revision: contentDigest,
				ContentDigest: lockfile.Digest(contentDigest), ArchiveDigest: lockfile.Digest(archiveDigest), Acquisition: lockfile.MarketplaceAcquisitionMirror,
			}}
		}
		userLock, err := lockfile.Encode(lockfile.Document{
			APIVersion: lockfile.APIVersionV2, Scope: lockfile.ScopeUser,
			Marketplaces: []lockfile.MarketplaceLock{{URL: server.URL, InstanceID: "mp", RegistryBindings: bindings, Resources: userResources}},
		})
		if err != nil {
			t.Fatalf("encode Work39 user lock: %v", err)
		}
		writeFile(t, fixture.userLockPath, string(userLock))
	}
	if mode == work39ModeOrgOptional {
		orgLock, err := lockfile.Encode(lockfile.Document{
			APIVersion: lockfile.APIVersionV2, Scope: lockfile.ScopeOrganization,
			Marketplaces: []lockfile.MarketplaceLock{{
				URL: server.URL, InstanceID: "mp",
				RegistryBindings: []lockfile.MarketplaceRegistryBinding{{Name: "source", RegistryID: "src"}},
				Resources: []lockfile.MarketplaceResourceLock{{
					RegistryName: "source", RegistryID: "src", Kind: "skill", Name: "review", Revision: contentDigest,
					ContentDigest: lockfile.Digest(contentDigest), ArchiveDigest: lockfile.Digest(archiveDigest), Acquisition: lockfile.MarketplaceAcquisitionMirror,
				}},
			}},
		})
		if err != nil {
			t.Fatalf("encode Work39 organization lock: %v", err)
		}
		writeFile(t, fixture.orgLockPath, string(orgLock))
	}
	writeFile(t, fixture.unrelatedMaterialized, "work39 protected materialized bytes\n")
	if bootstrap != nil {
		bootstrap["orgConfig"] = orgPath
		bootstrap["marketplaceEndpoint"] = server.URL
	}
	fixture.protected = work39ProtectedFiles(t, fixture)
	return fixture
}

func (fixture *work39MarketplaceFixture) latestMarketplacePublication() *work39MarketplacePublication {
	fixture.publicationMu.RLock()
	defer fixture.publicationMu.RUnlock()
	return fixture.latestPublication
}

func (fixture *work39MarketplaceFixture) marketplacePublicationForArchive(digest string) *work39MarketplacePublication {
	fixture.publicationMu.RLock()
	defer fixture.publicationMu.RUnlock()
	for _, publication := range fixture.publications {
		if publication.archiveDigest == digest {
			return publication
		}
	}
	return nil
}

type work39ProtectedFile struct {
	path   string
	exists bool
	mode   os.FileMode
	data   []byte
}

func work39ProtectedFiles(t *testing.T, fixture *work39MarketplaceFixture) []work39ProtectedFile {
	t.Helper()
	paths := []string{
		fixture.userConfigPath, fixture.userLockPath, fixture.orgConfigPath, fixture.orgLockPath,
		fixture.materializedPath, fixture.unrelatedMaterialized,
		filepath.Join(fixture.repo, ".agents", "config.yaml"), filepath.Join(fixture.repo, ".agents", "config.local.yaml"),
	}
	files := make([]work39ProtectedFile, 0, len(paths))
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil {
			if os.IsNotExist(err) {
				files = append(files, work39ProtectedFile{path: path})
				continue
			}
			t.Fatalf("capture Work39 protected file: %v", err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read Work39 protected file: %v", err)
		}
		files = append(files, work39ProtectedFile{path: path, exists: true, mode: info.Mode().Perm(), data: data})
	}
	return files
}
