package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

func TestResolvePlacePackagesUsesExactOfflineEvidence(t *testing.T) {
	profileBytes := []byte(placeAcquireProfileYAML)
	identity := placeAcquireProfileIdentity(profileBytes)
	files := []targetprofile.PackageFile{{SourcePath: "payload/instructions.md", DestinationPath: "mods/sample/instructions.md", Mode: 0o644, Bytes: []byte("resolver place\n")}}
	coordinate := store.ResourceCoordinate{Marketplace: "mp", Registry: "tools-id", Kind: "invented-app/mod", Name: "sample"}
	manualSetup := []string{"Enable the sample mod in Herdr"}
	artifact, err := hccartifact.NewPlaceArtifactWithMetadata(coordinate.Kind, coordinate.Name, identity, files, manualSetup)
	if err != nil {
		t.Fatal(err)
	}
	_, placeholder, archiveDigest, err := hccartifact.EncodeArchives(artifact)
	if err != nil {
		t.Fatal(err)
	}
	revision := placeAcquireRevision(t, coordinate, artifact, archiveDigest)
	revision.Requires = "[]"
	locked := lockedPlaceResource(revision)
	pin := config.MarketplaceResourcePin{
		RegistryID: "tools-id", RegistrySlug: "tools", Kind: locked.Kind, Name: locked.Name,
		Revision: locked.Revision, Digest: string(locked.ContentDigest), Acquisition: config.MarketplaceAcquisitionMirror,
		Direct: true, LockArchiveDigest: string(locked.ArchiveDigest), LockAssessmentDigest: string(locked.AssessmentDigest),
		LockHostPackageIdentity: *locked.HostPackageIdentity,
	}
	profilePin := config.MarketplaceResourcePin{
		RegistryID: "tools-id", RegistrySlug: "tools", Kind: "adapter", Name: identity.TargetID,
		Revision: identity.RevisionDigest, Digest: identity.RevisionDigest, Acquisition: config.MarketplaceAcquisitionMirror,
		Direct: true, LockProfileIdentity: identity,
	}
	cfg := &config.Config{Marketplaces: []config.MarketplaceEntry{{
		URL: "https://market.example", InstanceID: "mp", Source: config.UserPersonal,
		Resources: []config.MarketplaceResourcePin{profilePin, pin},
	}}}
	cache := NewCache(t.TempDir())
	writeLockedPlaceCache(t, cache, cfg.Marketplaces[0].URL, revision, placeholder)
	transport := &placeCountingTransport{}
	r := &Resolver{Cache: cache, HTTPClient: &http.Client{Transport: transport}}
	approved := map[targetprofile.Identity][]byte{identity: profileBytes}

	resolved, err := r.ResolvePlacePackages(context.Background(), cfg, approved, resolver.MarketplaceResolveModeCachedNoFetch)
	if err != nil {
		t.Fatalf("offline resolve: %v", err)
	}
	if len(resolved) != 1 || resolved[0].Pin.Name != pin.Name ||
		resolved[0].Revision.Assessment.AssessmentDigest != revision.Assessment.AssessmentDigest ||
		len(resolved[0].Files) != 1 || string(resolved[0].Files[0].Bytes) != string(files[0].Bytes) ||
		len(resolved[0].ManualSetup) != 1 || resolved[0].ManualSetup[0] != manualSetup[0] {
		t.Fatalf("resolved place packages = %+v", resolved)
	}
	if transport.requests.Load() != 0 {
		t.Fatalf("CachedNoFetch made %d HTTP requests", transport.requests.Load())
	}
	if out, err := r.ResolvePlacePackages(context.Background(), cfg, approved, resolver.MarketplaceResolveModeCached); err == nil || out != nil {
		t.Fatalf("unsupported mode result = %+v, %v", out, err)
	}
	if transport.requests.Load() != 0 {
		t.Fatal("unsupported mode issued HTTP")
	}
	before := transport.requests.Load()
	withoutApproval, err := r.ResolvePlacePackages(context.Background(), cfg, nil, resolver.MarketplaceResolveModeRefresh)
	if err != nil || len(withoutApproval) != 0 {
		t.Fatalf("missing approved profile = %+v, %v; want no acquisition", withoutApproval, err)
	}
	if transport.requests.Load() != before {
		t.Fatal("missing approved profile issued HTTP")
	}

	badCfg := *cfg
	badEntry := cfg.Marketplaces[0]
	badEntry.Resources = append([]config.MarketplaceResourcePin(nil), badEntry.Resources...)
	for i := range badEntry.Resources {
		if badEntry.Resources[i].Kind == pin.Kind {
			binding := badEntry.Resources[i].LockHostPackageIdentity
			binding.ProfileIdentity.RevisionDigest = "sha256:" + strings.Repeat("e", 64)
			binding.ProfileDigest = binding.ProfileIdentity.RevisionDigest
			badEntry.Resources[i].LockHostPackageIdentity = binding
		}
	}
	badCfg.Marketplaces = []config.MarketplaceEntry{badEntry}
	before = transport.requests.Load()
	if out, err := r.ResolvePlacePackages(context.Background(), &badCfg, approved, resolver.MarketplaceResolveModeRefresh); err == nil || out != nil || !strings.Contains(err.Error(), "marketplace.profile.revision-mismatch") {
		t.Fatalf("stale package binding result = %+v, %v", out, err)
	}
	if transport.requests.Load() != before {
		t.Fatal("stale package binding issued HTTP")
	}
	if out, err := r.ResolvePlacePackages(context.Background(), cfg, map[targetprofile.Identity][]byte{identity: []byte("invalid profile")}, resolver.MarketplaceResolveModeRefresh); err == nil || out != nil {
		t.Fatalf("invalid approved profile result = %+v, %v", out, err)
	}
	if transport.requests.Load() != before {
		t.Fatal("invalid approved profile issued HTTP")
	}

	var wellKnownRequests, packageRequests atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/.well-known/agent-marketplace.json" {
			wellKnownRequests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("different-instance", "https://market.example"))
			return
		}
		packageRequests.Add(1)
		http.NotFound(w, req)
	}))
	defer peer.Close()
	identityCfg := *cfg
	identityEntry := cfg.Marketplaces[0]
	identityEntry.URL = peer.URL
	identityCfg.Marketplaces = []config.MarketplaceEntry{identityEntry}
	identityCache := NewCache(t.TempDir())
	identityResolver := &Resolver{Cache: identityCache}
	if out, err := identityResolver.ResolvePlacePackages(context.Background(), &identityCfg, approved, resolver.MarketplaceResolveModeRefresh); err == nil ||
		out != nil || !strings.Contains(err.Error(), "instance ID mismatch") {
		t.Fatalf("well-known identity mismatch result = %+v, %v", out, err)
	}
	if wellKnownRequests.Load() != 1 || packageRequests.Load() != 0 {
		t.Fatalf("identity mismatch requests: well-known=%d package=%d", wellKnownRequests.Load(), packageRequests.Load())
	}
	if entries, err := os.ReadDir(identityCache.root); err != nil || len(entries) != 0 {
		t.Fatalf("identity mismatch wrote cache files: entries=%v err=%v", entries, err)
	}

	emptyCacheResolver := &Resolver{Cache: NewCache(t.TempDir()), HTTPClient: &http.Client{Transport: transport}}
	if out, err := emptyCacheResolver.ResolvePlacePackages(context.Background(), cfg, approved, resolver.MarketplaceResolveModeCachedNoFetch); err == nil || out != nil {
		t.Fatalf("missing offline cache result = %+v, %v", out, err)
	}
	if transport.requests.Load() != before {
		t.Fatal("missing offline cache issued HTTP")
	}
}

type placeCountingTransport struct{ requests atomic.Int32 }

func (t *placeCountingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	t.requests.Add(1)
	return nil, errors.New("unexpected HTTP request")
}

func TestPrepareScopedInstallValidatesRegistryIdentity(t *testing.T) {
	var revisionRequests atomic.Int32
	serve := func(registryID string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch req.URL.Path {
			case "/.well-known/agent-marketplace.json":
				_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("mp", "https://market.example"))
			case "/api/v1/registries/tools":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id": registryID, "slug": "tools", "ref": "main",
					"origins": []string{"https://git.example/tools.git"},
					"roots":   []map[string]string{{"path": ".", "source_harness": "factory"}}, "acquisition": "mirror", "listed": true,
				})
			default:
				if strings.Contains(req.URL.Path, "/revisions/") {
					revisionRequests.Add(1)
				}
				http.NotFound(w, req)
			}
		}))
	}
	ecFor := func(url string) config.EffectiveConfig {
		return config.EffectiveConfig{Merged: &config.Config{Marketplaces: []config.MarketplaceEntry{{
			URL: url, InstanceID: "mp", Source: config.UserPersonal,
		}}}}
	}
	locatorFor := func(url string) MarketplaceLocator {
		return MarketplaceLocator{
			URL: url, Registry: "tools", RegistryID: "tools-id",
			Kind: "invented-app/mod", Name: "sample",
			Revision: "sha256:" + strings.Repeat("b", 64),
		}
	}
	// A slug that resolves to a different immutable ID is refused before any
	// revision metadata request.
	mismatched := serve("other-id")
	defer mismatched.Close()
	if _, err := NewResolver().PrepareScopedInstall(context.Background(), ecFor(mismatched.URL), "", locatorFor(mismatched.URL), nil); err == nil ||
		!strings.Contains(err.Error(), `resolved to`) {
		t.Fatalf("mismatched registry identity result = %v", err)
	}
	// The matching ID proceeds past registry validation; this fixture has no
	// revision endpoint, so failure must name the metadata fetch, not the
	// registry identity.
	matched := serve("tools-id")
	defer matched.Close()
	_, err := NewResolver().PrepareScopedInstall(context.Background(), ecFor(matched.URL), "", locatorFor(matched.URL), nil)
	if err == nil || !strings.Contains(err.Error(), "acquire place package metadata") {
		t.Fatalf("matching registry identity result = %v", err)
	}
	// A discovery result whose revision and content digest disagree is refused
	// before any revision metadata request.
	digestMismatch := locatorFor(matched.URL)
	digestMismatch.Digest = "sha256:" + strings.Repeat("c", 64)
	before := revisionRequests.Load()
	if _, err := NewResolver().PrepareScopedInstall(context.Background(), ecFor(matched.URL), "", digestMismatch, nil); err == nil ||
		!strings.Contains(err.Error(), "does not match its pinned revision") {
		t.Fatalf("digest mismatch result = %v", err)
	}
	if got := revisionRequests.Load(); got != before {
		t.Fatalf("digest mismatch issued %d revision requests, want none", got-before)
	}
}
