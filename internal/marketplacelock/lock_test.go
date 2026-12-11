package marketplacelock

import (
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"reflect"
	"strings"
	"testing"
)

// spec: resource-prerequisites/updating-a-requiring-resource-prunes-its-stale-requires-held-pins
func TestReachableResourcesPrunesRequiresHeldRecordAfterParentUpdate(t *testing.T) {
	oldDigest := lockfile.Digest("sha256:" + strings.Repeat("a", 64))
	newDigest := lockfile.Digest("sha256:" + strings.Repeat("b", 64))
	childDigest := lockfile.Digest("sha256:" + strings.Repeat("c", 64))
	v4 := &config.V4Config{
		Sources: map[string]config.V4Source{"hosted": {Kind: config.V4SourceMarketplace}},
		Requests: []config.V4ResourceRequest{
			{SourceName: "hosted", Registry: "tools", Kind: "skill", Name: "parent"},
		},
	}
	resources := []lockfile.MarketplaceResourceLock{
		{RegistryName: "tools", RegistryID: "registry-id", Kind: "skill", Name: "parent", ContentDigest: newDigest},
		{RegistryName: "tools", RegistryID: "registry-id", Kind: "skill", Name: "helper", ContentDigest: childDigest, SelectedBy: []lockfile.MarketplaceSelectionLock{
			{RegistryID: "registry-id", Kind: "skill", Name: "parent", Revision: oldDigest},
		}},
	}
	retained, err := reachableResources(v4, "hosted", resources)
	if err != nil {
		t.Fatal(err)
	}
	if len(retained) != 1 || retained[0].Name != "parent" {
		t.Fatalf("stale requires edge must drop the record it alone held, retained = %#v", retained)
	}
	for _, record := range retained {
		for _, edge := range record.SelectedBy {
			if edge.Kind != "" {
				t.Fatalf("rewrite must not add requires edges, got %#v", edge)
			}
		}
	}
}

// spec: resource-prerequisites/unrelated-lock-rewrites-keep-valid-requires-edges
func TestReachableResourcesKeepsValidRequiresEdges(t *testing.T) {
	parentDigest := lockfile.Digest("sha256:" + strings.Repeat("a", 64))
	goneDigest := lockfile.Digest("sha256:" + strings.Repeat("b", 64))
	childDigest := lockfile.Digest("sha256:" + strings.Repeat("c", 64))
	validEdge := lockfile.MarketplaceSelectionLock{RegistryID: "registry-id", Kind: "skill", Name: "parent", Revision: parentDigest}
	v4 := &config.V4Config{
		Sources: map[string]config.V4Source{"hosted": {Kind: config.V4SourceMarketplace}},
		Requests: []config.V4ResourceRequest{
			{SourceName: "hosted", Registry: "tools", Kind: "skill", Name: "parent"},
			{SourceName: "hosted", Registry: "tools", Kind: "skill", Name: "sibling"},
		},
	}
	resources := []lockfile.MarketplaceResourceLock{
		{RegistryName: "tools", RegistryID: "registry-id", Kind: "skill", Name: "parent", ContentDigest: parentDigest},
		{RegistryName: "tools", RegistryID: "registry-id", Kind: "skill", Name: "helper", ContentDigest: childDigest, SelectedBy: []lockfile.MarketplaceSelectionLock{
			validEdge,
			{RegistryID: "registry-id", Kind: "skill", Name: "gone", Revision: goneDigest},
		}},
		{RegistryName: "tools", RegistryID: "registry-id", Kind: "skill", Name: "sibling", ContentDigest: childDigest},
	}
	retained, err := reachableResources(v4, "hosted", resources)
	if err != nil {
		t.Fatal(err)
	}
	var helper *lockfile.MarketplaceResourceLock
	for i := range retained {
		if retained[i].Name == "helper" {
			helper = &retained[i]
		}
	}
	if helper == nil {
		t.Fatalf("requires edge with a live parent must keep its record, retained = %#v", retained)
		return
	}
	if !reflect.DeepEqual(helper.SelectedBy, []lockfile.MarketplaceSelectionLock{validEdge}) {
		t.Fatalf("dangling requires edges must drop while valid ones stay, got %#v", helper.SelectedBy)
	}
}
