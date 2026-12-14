package session

import (
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
)

func adapterDiscoveryOutcomes() []marketplace.DiscoveryOutcome {
	return []marketplace.DiscoveryOutcome{{
		Endpoint: config.MarketplaceEntry{Alias: "corp", URL: "https://mp.example.com"},
		Items: []mpapi.ResourceListItem{
			{RegistryID: "reg-1", RegistrySlug: "main", Kind: "adapter", Name: "herdr-app", Revision: "r1", ContentDigest: "sha256:aaa", Availability: mpapi.AvailabilityAvailable},
			{RegistryID: "reg-1", RegistrySlug: "main", Kind: "herdr-app/mod", Name: "toggle-grid", Revision: "r2", ContentDigest: "sha256:bbb", Availability: mpapi.AvailabilityAvailable},
			{RegistryID: "reg-1", RegistrySlug: "main", Kind: "skill", Name: "lint", Revision: "r3", ContentDigest: "sha256:ccc", Availability: mpapi.AvailabilityAvailable},
			{RegistryID: "reg-1", RegistrySlug: "main", Kind: "collection", Name: "bundle", Revision: "r4", ContentDigest: "sha256:ddd", Availability: mpapi.AvailabilityAvailable},
		},
	}}
}

// spec: tui-navigation/browse-search-and-toggle-a-marketplace-adapter-resource-from-the-tui
func TestDiscoveryRowsIncludeAdapterKinds(t *testing.T) {
	rows := DiscoveryRows(adapterDiscoveryOutcomes())
	if len(rows) != 4 {
		t.Fatalf("expected adapter, scoped resource, skill, and collection rows, got %d: %+v", len(rows), rows)
	}
	var adapter, resource, skillRow, collection *Row
	for i := range rows {
		switch rows[i].Artifact.Name {
		case "herdr-app":
			adapter = &rows[i]
		case "toggle-grid":
			resource = &rows[i]
		case "lint":
			skillRow = &rows[i]
		case "bundle":
			collection = &rows[i]
		}
	}
	if adapter == nil || adapter.KindLabel() != "adapter" {
		t.Fatalf("adapter row missing or mislabeled: %+v", adapter)
	}
	if resource == nil || resource.KindLabel() != "herdr-app.mod" {
		t.Fatalf("scoped resource row missing or mislabeled: %+v", resource)
	}
	if skillRow == nil || skillRow.KindLabel() != "skill" {
		t.Fatalf("skill row missing or mislabeled: %+v", skillRow)
	}
	if collection == nil || collection.KindLabel() != "collection" {
		t.Fatalf("collection row missing or mislabeled: %+v", collection)
	}
	if !MarketplaceDiscoveryInstallable(*resource) {
		t.Fatalf("scoped adapter resource discovery row should be installable")
	}
	for _, row := range []*Row{adapter, resource, skillRow} {
		row.EnsureSearchable()
	}
	if adapter.HasWordWithPrefix("skill") {
		t.Fatal("adapter profile search index contains the ordinary skill prefix")
	}
	if resource.HasWordWithPrefix("skill") {
		t.Fatal("scoped adapter resource search index contains the ordinary skill prefix")
	}
	if !skillRow.HasWordWithPrefix("skill") {
		t.Fatal("ordinary Marketplace skill search index lost the skill prefix")
	}
}

// spec: tui-navigation/browse-search-and-toggle-a-marketplace-adapter-resource-from-the-tui
func TestAdapterDiscoveryRowToggleEligibility(t *testing.T) {
	rows := DiscoveryRows(adapterDiscoveryOutcomes())
	for i := range rows {
		r := rows[i]
		switch r.Artifact.Name {
		case "herdr-app":
			if got := RowToggleDenialFor(r); got != RowTogglePlaceManaged {
				t.Fatalf("adapter profile row should be place-managed, got %v", got)
			}
		case "toggle-grid":
			if got := RowToggleDenialFor(r); got != RowToggleEligible {
				t.Fatalf("scoped adapter resource row should be toggle-eligible, got %v", got)
			}
		}
	}
}

// spec: tui-navigation/browse-search-and-toggle-a-marketplace-adapter-resource-from-the-tui
func TestAdapterDiscoveryInstallOptionsScopedLocator(t *testing.T) {
	rows := DiscoveryRows(adapterDiscoveryOutcomes())
	var resource *Row
	for i := range rows {
		if rows[i].Artifact.Name == "toggle-grid" {
			resource = &rows[i]
		}
	}
	if resource == nil {
		t.Fatalf("scoped adapter resource row missing")
	}
	options, err := DiscoveryInstallOptions("/repo", *resource, pipeline.ScopeUser)
	if err != nil {
		t.Fatalf("scoped adapter resource options failed: %v", err)
	}
	if options.HasKind {
		t.Fatalf("scoped adapter resource must not carry an ir kind flag")
	}
	if options.Scope != pipeline.ScopeUser || !options.ScopeSpecified {
		t.Fatalf("scoped adapter resource must target user scope, got %+v", options)
	}
	exact := options.ExactMarketplaceLocator
	if exact == nil || exact.Kind != "herdr-app/mod" || exact.Name != "toggle-grid" || exact.Digest != "sha256:bbb" {
		t.Fatalf("scoped adapter resource must carry the exact locator, got %+v", exact)
	}
	if exact.Registry != "main" || exact.RegistryID != "reg-1" {
		t.Fatalf("scoped locator must resolve by slug and verify the immutable ID, got %+v", exact)
	}
}
