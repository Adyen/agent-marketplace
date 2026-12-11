package pipeline

import (
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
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
