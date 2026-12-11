package pipeline

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"testing"
)

func layerCollectionPins(t *testing.T, fake *layerMarketplaceServer, skillName, collName string) []config.MarketplaceResourcePin {
	t.Helper()
	registry := fake.addRegistry(t, "source")
	fake.addSkill(t, registry, skillName)
	member := fake.resources["source/skill/"+skillName]
	fake.addCollection(t, registry, collName, []hccartifact.CollectionMemberEntry{
		{Kind: "skill", Name: skillName, RegistryID: string(registry.ID), Revision: string(member.revision.ContentDigest)},
	})
	resolver := &marketplace.Resolver{}
	plan, err := resolver.PrepareLocator(context.Background(), config.MarketplaceEntry{URL: fake.URL, InstanceID: fake.instanceID},
		marketplace.MarketplaceLocator{URL: fake.URL, Registry: "source", Kind: "collection", Name: collName}, nil)
	if err != nil {
		t.Fatalf("PrepareLocator: %v", err)
	}
	return marketplaceInstallPins(plan)
}
