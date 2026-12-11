package marketplace

import (
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	marketplaceartifact "github.com/Adyen/agent-marketplace/pkg/marketplace/artifact"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	lookupCommitA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	lookupHelperD = "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
)

func lookupOccurrence(commit, manifestDigest string) mpapi.ExactRegistryOccurrence {
	return mpapi.ExactRegistryOccurrence{
		RegistryID:                     "src",
		Ref:                            "main",
		Roots:                          []store.RegistryRoot{{Path: "tools"}},
		Commit:                         commit,
		RegistryRevisionManifestDigest: store.RevisionDigest(manifestDigest),
		Acquisition:                    store.AcquisitionIndexOnly,
		AcquisitionOrigin:              "https://example.com/org/repo.git",
		OccurredAt:                     time.Unix(1, 0).UTC(),
	}
}

func lookupManifest(t *testing.T, resources ...marketplaceartifact.RevisionResource) ([]byte, string) {
	t.Helper()
	payload, digest, err := marketplaceartifact.CanonicalRegistryRevisionPayload(marketplaceartifact.RegistryRevisionManifest{
		SchemaVersion: marketplaceartifact.RegistryRevisionSchemaV1,
		Generator:     marketplaceartifact.RegistryRevisionGeneratorV1,
		Resources:     resources,
	})
	if err != nil {
		t.Fatalf("encode manifest: %v", err)
	}
	return payload, digest
}

func lookupEntry(server *httptest.Server) config.MarketplaceEntry {
	return config.MarketplaceEntry{URL: server.URL, InstanceID: "mp"}
}

// spec: resource-prerequisites/registry-commit-lookup-does-not-fall-back-to-the-current-revision
func TestLookupRequirementPinnedCommitNoCurrentFallback(t *testing.T) {
	manifest, digest := lookupManifest(t,
		marketplaceartifact.RevisionResource{Kind: "skill", Name: "other", ContentDigest: lookupHelperD},
	)
	var resourceRouteHit bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/registries/src/occurrences/"+lookupCommitA:
			_ = json.NewEncoder(w).Encode(lookupOccurrence(lookupCommitA, digest))
		case r.URL.Path == "/api/v1/manifests/"+digest:
			_, _ = w.Write(manifest)
		case strings.HasPrefix(r.URL.Path, "/api/v1/resources/"):
			resourceRouteHit = true
			// Serve a current revision that would wrongly satisfy the lookup.
			revision := assessedRevision(store.ResourceRevision{
				Coordinate:    store.ResourceCoordinate{Marketplace: "mp", Registry: "src", Kind: "skill", Name: "helper"},
				ContentDigest: store.RevisionDigest(lookupHelperD),
			})
			_ = json.NewEncoder(w).Encode(revision)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer server.Close()

	r := &Resolver{Cache: NewCache(t.TempDir())}
	result, err := r.LookupMarketplaceRequirement(t.Context(), resolver.MarketplaceRequirementQuery{
		Entry:          lookupEntry(server),
		RegistryID:     "src",
		SameRegistry:   true,
		RegistryCommit: lookupCommitA,
		Kind:           "skill",
		Name:           "helper",
	})
	if err != nil {
		t.Fatalf("lookup = %v", err)
	}
	if result.Found {
		t.Fatalf("lookup must not fall back to the current revision, got %+v", result)
	}
	if resourceRouteHit {
		t.Fatal("pinned-commit lookup touched the current resource route")
	}
}

// spec: resource-prerequisites/missing-candidate-has-not-found-reason
func TestLookupRequirementUnavailableRevisionsAreNotFound(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusGone, http.StatusNotFound} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, http.StatusText(status), status)
			}))
			defer server.Close()

			r := &Resolver{Cache: NewCache(t.TempDir())}
			result, err := r.LookupMarketplaceRequirement(t.Context(), resolver.MarketplaceRequirementQuery{
				Entry:        lookupEntry(server),
				RegistryID:   "src",
				RegistrySlug: "src",
				Kind:         "skill",
				Name:         "helper",
			})
			if err != nil {
				t.Fatalf("status %d lookup error = %v, want not-found", status, err)
			}
			if result.Found {
				t.Fatalf("status %d lookup = %+v, want not found", status, result)
			}
		})
	}
}

// spec: resource-prerequisites/unestablished-source-root-leaves-a-path-hint-unresolved
func TestLookupRequirementOccurrenceErrorsStayFailures(t *testing.T) {
	revision := assessedRevisionOccurrence(store.ResourceRevision{
		Coordinate:    store.ResourceCoordinate{Marketplace: "mp", Registry: "src", Kind: "skill", Name: "helper"},
		ContentDigest: store.RevisionDigest(lookupHelperD),
	}, lookupCommitA, "sha256:"+strings.Repeat("e", 64))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/resources/src/skill/helper":
			_ = json.NewEncoder(w).Encode(revision)
		case strings.HasPrefix(r.URL.Path, "/api/v1/registries/src/occurrences/"):
			http.Error(w, "blocked", http.StatusForbidden)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer server.Close()

	r := &Resolver{Cache: NewCache(t.TempDir())}
	result, err := r.LookupMarketplaceRequirement(t.Context(), resolver.MarketplaceRequirementQuery{
		Entry:        lookupEntry(server),
		RegistryID:   "src",
		RegistrySlug: "src",
		Kind:         "skill",
		Name:         "helper",
		Path:         "tools",
	})
	if err == nil {
		t.Fatalf("a blocked occurrence fetch must surface as an error, got %+v", result)
	}
}
