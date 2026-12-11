package resolver

import (
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

func requiredCollectionFixture(provider int) (*config.Config, map[string][]catalog.Entry) {
	cfg := &config.Config{Registries: []config.RegistryEntry{
		{URL: "git@example.invalid:mandatory.git", Ref: "main", Required: true, Source: config.Organization},
		{URL: "git@example.invalid:optional.git", Ref: "main", Source: config.RepoCommitted},
	}}
	setCatalogKeys(cfg)
	catalogs := map[string][]catalog.Entry{
		cfg.Registries[0].CatalogKey: {
			{Kind: ir.KindSkill, Name: "mandatory-alpha"},
			{Kind: ir.KindSkill, Name: "mandatory-beta"},
		},
		cfg.Registries[1].CatalogKey: {{Kind: ir.KindSkill, Name: "optional-member"}},
	}
	member := "optional-member"
	if provider == 0 {
		member = "mandatory-alpha"
	}
	key := cfg.Registries[provider].CatalogKey
	catalogs[key] = append(catalogs[key], catalog.Entry{Kind: ir.KindCollection, Name: "shared", Resource: ir.NewCollection("shared", "1.0.0", "shared", []ir.CollectionMember{{Kind: ir.KindSkill, Name: member}}, nil, nil, ir.SourceRef{})})
	return cfg, catalogs
}
