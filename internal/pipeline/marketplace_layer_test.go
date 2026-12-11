package pipeline

import (
	"context"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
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

type layerMarketplaceResource struct {
	kind          string
	name          string
	revision      store.AssessedResourceRevision
	raw           []byte
	archiveDigest string
	availability  string
}

type layerMarketplaceServer struct {
	*httptest.Server
	requests   atomic.Int32
	failLatest atomic.Bool
	missing    map[string]bool
	paths      []string
	pathsMu    sync.Mutex
	instanceID string
	registries map[string]store.Registry
	resources  map[string]layerMarketplaceResource
	manifests  map[string][]byte
}

func newLayerMarketplaceServer(t *testing.T) *layerMarketplaceServer {
	t.Helper()
	fake := &layerMarketplaceServer{
		instanceID: "mp",
		registries: map[string]store.Registry{},
		resources:  map[string]layerMarketplaceResource{},
		missing:    map[string]bool{},
		manifests:  map[string][]byte{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/agent-marketplace.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown(fake.instanceID, "http://"+r.Host))
	})
	mux.HandleFunc("/api/v1/registries/", func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/api/v1/registries/")
		registry, ok := fake.registries[key]
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(mpapi.RegistryDTO{
			ID: registry.ID, Slug: registry.Slug, Aliases: registry.Aliases, Origins: registry.Origins,
			Ref: registry.Ref, Roots: registry.Roots, Acquisition: registry.Acquisition,
			License: registry.License, Listed: registry.Listed,
		})
	})
	mux.HandleFunc("/api/v1/resources/", func(w http.ResponseWriter, r *http.Request) {
		if fake.failLatest.Load() {
			http.Error(w, "server error", http.StatusInternalServerError)
			return
		}
		segments := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/resources/"), "/")
		if len(segments) != 3 && len(segments) != 5 {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if len(segments) == 3 && fake.missing[segments[1]+"/"+segments[2]] {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		resource, ok := fake.resources[segments[0]+"/"+segments[1]+"/"+segments[2]]
		if !ok {
			if registry, routed := fake.registries[segments[0]]; routed {
				resource, ok = fake.resources[registry.Slug+"/"+segments[1]+"/"+segments[2]]
			}
		}
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if len(segments) == 5 && (segments[3] != "revisions" || segments[4] != string(resource.revision.ContentDigest)) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		response := struct {
			store.AssessedResourceRevision
			CurrentAvailability any `json:"current_availability,omitempty"`
		}{AssessedResourceRevision: resource.revision}
		if resource.availability != "" {
			response.CurrentAvailability = map[string]any{"availability": resource.availability}
		}
		_ = json.NewEncoder(w).Encode(response)
	})
	mux.HandleFunc("/api/v1/artifacts/sha256/", func(w http.ResponseWriter, r *http.Request) {
		hexDigest := strings.TrimPrefix(r.URL.Path, "/api/v1/artifacts/sha256/")
		for _, resource := range fake.resources {
			if strings.TrimPrefix(resource.archiveDigest, "sha256:") == hexDigest {
				w.Header().Set("Content-Type", "application/vnd.agent-marketplace.artifact.v1.tar+gzip")
				_, _ = w.Write(resource.raw)
				return
			}
		}
		http.Error(w, "not found", http.StatusNotFound)
	})
	mux.HandleFunc("/api/v1/manifests/", func(w http.ResponseWriter, r *http.Request) {
		payload, ok := fake.manifests[strings.TrimPrefix(r.URL.Path, "/api/v1/manifests/")]
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	})
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.requests.Add(1)
		fake.pathsMu.Lock()
		fake.paths = append(fake.paths, r.Method+" "+r.URL.Path)
		fake.pathsMu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(fake.Close)
	return fake
}

func (f *layerMarketplaceServer) addRegistry(t *testing.T, slug string) store.Registry {
	t.Helper()
	registry := store.Registry{
		ID: store.RegistryID(slug + "-id"), Slug: slug, Origins: []string{"https://example.com/" + slug + ".git"},
		Ref: "main", Roots: []store.RegistryRoot{{Path: ".agents"}}, Acquisition: store.AcquisitionMirror, Listed: true,
	}
	f.registries[slug] = registry
	f.registries[string(registry.ID)] = registry
	return registry
}

func layerAssessedRevision(revision store.ResourceRevision) store.AssessedResourceRevision {
	assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate: revision.Coordinate, ContentDigest: revision.ContentDigest,
		AnalyzerVersion: "test-analyzer", PolicyDigest: store.PolicyDigest("sha256:" + strings.Repeat("c", 64)),
		Decision: store.AssessmentDecisionAllow, InspectionManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("d", 64)),
		AssessedAt: time.Unix(1, 0).UTC(),
	})
	if err != nil {
		panic(err)
	}
	return store.AssessedResourceRevision{
		ResourceRevision: revision,
		Assessment:       assessment,
		Occurrence: store.ResourceOccurrence{
			Coordinate: revision.Coordinate, ContentDigest: revision.ContentDigest,
			Commit: strings.Repeat("a", 40), ManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("b", 64)),
		},
	}
}

func (f *layerMarketplaceServer) addSkill(t *testing.T, registry store.Registry, name string) {
	t.Helper()
	f.setSkill(t, registry, name, name+" body")
}

func (f *layerMarketplaceServer) setSkill(t *testing.T, registry store.Registry, name, body string) {
	t.Helper()
	skill := ir.NewSkill(name, name+" description", body, []string{"user"}, nil, ir.SourceRef{})
	artifact, err := hccartifact.FromIR(skill)
	if err != nil {
		t.Fatalf("FromIR: %v", err)
	}
	artifact.Manifest.RegistryID = string(registry.ID)
	artifact.Manifest.RegistrySlug = registry.Slug
	artifact.Manifest.Revision = artifact.Manifest.ContentDigest
	raw, archiveDigest, err := hccartifact.Encode(artifact)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	f.resources[registry.Slug+"/skill/"+name] = layerMarketplaceResource{
		kind: "skill", name: name, raw: raw, archiveDigest: archiveDigest,
		revision: layerAssessedRevision(store.ResourceRevision{
			Coordinate:    store.ResourceCoordinate{Marketplace: store.MarketplaceID(f.instanceID), Registry: registry.ID, Kind: "skill", Name: name},
			ContentDigest: store.RevisionDigest(artifact.Manifest.ContentDigest),
			ArchiveDigest: store.ArchiveDigest(archiveDigest),
		}),
	}
}

func (f *layerMarketplaceServer) addCollection(t *testing.T, registry store.Registry, name string, members []hccartifact.CollectionMemberEntry) {
	t.Helper()
	payload, manifestDigest, err := hccartifact.EncodeCollectionManifest(hccartifact.CollectionManifest{
		SchemaVersion: hccartifact.CollectionSchemaV1, Name: name, Members: members,
	})
	if err != nil {
		t.Fatalf("EncodeCollectionManifest: %v", err)
	}
	f.manifests[manifestDigest] = payload
	f.resources[registry.Slug+"/collection/"+name] = layerMarketplaceResource{
		kind: "collection", name: name,
		revision: layerAssessedRevision(store.ResourceRevision{
			Coordinate:    store.ResourceCoordinate{Marketplace: store.MarketplaceID(f.instanceID), Registry: registry.ID, Kind: "collection", Name: name},
			ContentDigest: store.RevisionDigest(manifestDigest),
		}),
	}
}

func writeFileMode(t *testing.T, path string, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func layerMarketplaceLockDoc(t *testing.T, lockPath string) lockfile.Document {
	t.Helper()
	data, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatalf("read lock %q: %v", lockPath, err)
	}
	doc, err := lockfile.Decode(data)
	if err != nil {
		t.Fatalf("decode lock %q: %v", lockPath, err)
	}
	return doc
}

func marketplaceLockResource(doc lockfile.Document, kind, name string) *lockfile.MarketplaceResourceLock {
	for i := range doc.Marketplaces {
		for j := range doc.Marketplaces[i].Resources {
			if doc.Marketplaces[i].Resources[j].Kind == kind && doc.Marketplaces[i].Resources[j].Name == name {
				return &doc.Marketplaces[i].Resources[j]
			}
		}
	}
	return nil
}

func layerPreparePins(t *testing.T, fake *layerMarketplaceServer, kind, name string) []config.MarketplaceResourcePin {
	t.Helper()
	resolver := &marketplace.Resolver{}
	plan, err := resolver.PrepareLocator(context.Background(), config.MarketplaceEntry{URL: fake.URL, InstanceID: fake.instanceID},
		marketplace.MarketplaceLocator{URL: fake.URL, Registry: "source", Kind: kind, Name: name},
		[]hcc.Target{hcc.TargetDevin})
	if err != nil {
		t.Fatalf("PrepareLocator: %v", err)
	}
	return marketplaceInstallPins(plan)
}
