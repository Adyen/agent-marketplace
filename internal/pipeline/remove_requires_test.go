package pipeline

import (
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

// spec: resource-removal/requires-held-removal-is-not-reported-as-a-collection-member
func TestRequiresHeldPinResolvesAsRequiresHeldNotCollectionOnly(t *testing.T) {
	cfg := &config.Config{Marketplaces: []config.MarketplaceEntry{{
		URL:        "https://market.example",
		InstanceID: "mp",
		Resources: []config.MarketplaceResourcePin{{
			RegistryID: "registry-id",
			Kind:       "skill",
			Name:       "helper",
			Digest:     "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			RequiresEdges: config.MarketplaceRequirementEdgesFrom([]config.MarketplaceRequirementEdge{{
				RegistryID: "registry-id", Kind: "skill", Name: "parent",
				Revision: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			}}),
		}},
	}}}

	pin, entry, matches := marketplaceRequiresHeldPinMatches(cfg, "helper", ir.KindSkill, true)
	if matches != 1 || pin.Name != "helper" || entry.InstanceID != "mp" {
		t.Fatalf("requires-held pin must resolve through the requires-held path, got matches=%d pin=%#v", matches, pin)
	}
	if _, _, ok := marketplaceCollectionOnlyPinByName(cfg, "helper", ir.KindSkill, true); ok {
		t.Fatal("requires-held pin must not be reported as held only through a collection")
	}
}

func TestRequiresHeldPinMatchesCountsSameNamedPinsAcrossEntries(t *testing.T) {
	heldPin := config.MarketplaceResourcePin{
		RegistryID:   "registry-id",
		RegistrySlug: "tools",
		Kind:         "skill",
		Name:         "helper",
		Digest:       "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		RequiresEdges: config.MarketplaceRequirementEdgesFrom([]config.MarketplaceRequirementEdge{{
			RegistryID: "registry-id", Kind: "skill", Name: "parent",
			Revision: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		}}),
	}
	first := config.MarketplaceEntry{URL: "https://market-a.example", InstanceID: "mp-a", Source: config.RepoCommitted, Resources: []config.MarketplaceResourcePin{heldPin}}
	second := config.MarketplaceEntry{URL: "https://market-b.example", InstanceID: "mp-b", Source: config.RepoCommitted, Resources: []config.MarketplaceResourcePin{heldPin}}
	cfg := &config.Config{Marketplaces: []config.MarketplaceEntry{
		first,
		second,
	}}

	if _, _, matches := marketplaceRequiresHeldPinMatches(cfg, "helper", ir.KindSkill, true); matches != 2 {
		t.Fatalf("same-named requires-held pins across entries must be counted as ambiguous, got matches=%d", matches)
	}
	cfg.MarketplaceExclusions = []config.MarketplaceExclusion{{
		URL: first.URL, Locator: "tools/skill/helper", Source: config.RepoCommitted,
	}}
	_, entry, matches := marketplaceRequiresHeldPinMatches(cfg, "helper", ir.KindSkill, true)
	if matches != 1 || entry.URL != second.URL {
		t.Fatalf("exactly excluded endpoint was not skipped: matches=%d entry=%#v", matches, entry)
	}
}
