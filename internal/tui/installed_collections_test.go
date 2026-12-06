package tui

import (
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/session"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"strings"
	"testing"
)

func installedCollectionFixtures() (*config.Config, map[string]catalogInfo, resolver.ResolvedArtifact, config.MarketplaceEntry, config.MarketplaceResourcePin) {
	digest := "sha256:" + strings.Repeat("c", 64)
	gitCollection := ir.NewCollection("tools", "", "", []ir.CollectionMember{{Name: "alpha", Kind: ir.KindSkill}}, nil, nil, ir.SourceRef{})
	gitCfg := &config.Config{Registries: []config.RegistryEntry{{
		URL: "git@example.com:repo.git", Ref: "main", CatalogKey: "git-key", Source: config.RepoCommitted,
		Collections: config.KindSelector{Include: []string{"tools"}},
	}}}
	catalogs := map[string]catalogInfo{"git-key": {Entries: []catalog.Entry{
		{Kind: ir.KindCollection, Name: "tools", Resource: gitCollection, Path: "/cache/repo/collections/tools"},
		{Kind: ir.KindSkill, Name: "alpha", Path: "/cache/repo/alpha"},
	}}}
	gitRoot := resolver.ResolvedArtifact{
		Entry:       catalog.Entry{Kind: ir.KindCollection, Name: "tools", Resource: gitCollection},
		RegistryURL: "git@example.com:repo.git", Ref: "main", Source: config.RepoCommitted,
		CatalogKey: "git-key",
	}
	entry := config.MarketplaceEntry{
		URL: "https://market.example", InstanceID: "market-id", Source: config.UserPersonal,
		Resources: []config.MarketplaceResourcePin{{
			RegistryID: "collections", RegistrySlug: "collections", Kind: "collection", Name: "bundle", Revision: digest, Digest: digest,
			Acquisition: config.MarketplaceAcquisitionMirror, Direct: true,
		}},
	}
	return gitCfg, catalogs, gitRoot, entry, entry.Resources[0]
}

func collectionRowsNamed(rows []row, name string) []row {
	var out []row
	for _, r := range rows {
		if r.Artifact.Kind == ir.KindCollection && r.Artifact.Name == name {
			out = append(out, r)
		}
	}
	return out
}

// spec: tui-startup/provisional-selected-collection-row-is-installed
func TestProvisionalRowsRenderSelectedCollectionsAsInstalled(t *testing.T) {
	gitCfg, _, _, entry, pin := installedCollectionFixtures()
	nested := pin
	nested.Name = "nested-bundle"
	nested.Direct = false
	nested.SelectedBy = config.MarketplaceSelectionsFrom([]config.MarketplaceSelection{{RegistryID: "collections", Name: "bundle", Revision: pin.Revision}})
	entry.Resources = append(entry.Resources, nested)
	cfg := &config.Config{Registries: gitCfg.Registries, Marketplaces: []config.MarketplaceEntry{entry}}

	rows := session.BuildProvisionalRows(cfg, nil, nil)

	gitRows := collectionRowsNamed(rows, "tools")
	if len(gitRows) != 1 || gitRows[0].IsAvailable || !gitRows[0].EnabledProject || !gitRows[0].PendingVerification {
		t.Fatalf("provisional Git collection rows = %#v, want one pending installed project row", gitRows)
	}
	mpRows := collectionRowsNamed(rows, "bundle")
	if len(mpRows) != 1 || mpRows[0].IsAvailable || !mpRows[0].EnabledGlobal || !mpRows[0].PendingVerification {
		t.Fatalf("provisional Marketplace collection rows = %#v, want one pending installed global row", mpRows)
	}
	if got := collectionRowsNamed(rows, "nested-bundle"); len(got) != 0 {
		t.Fatalf("non-direct nested collection pin must stay out of provisional rows, got %#v", got)
	}
}
