package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/skill"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"strings"
	"testing"
)

func marketplaceDiscoveryRow(kind, name string, availability mpapi.Availability) row {
	irKind, ok := skill.ParseKind(kind)
	if !ok {
		irKind = ir.KindSkill
	}
	return row{
		Artifact: resolver.ResolvedArtifact{
			Entry:                 catalog.Entry{Kind: irKind, Name: name, Description: "discovered " + name},
			IsMarketplace:         true,
			MarketplaceURL:        "https://market.example",
			MarketplaceInstanceID: "instance-1",
			MarketplaceRegistryID: "registry-1",
		},
		IsAvailable: true,
		MarketplaceDiscovery: &marketplaceDiscovery{
			Endpoint: config.MarketplaceEntry{URL: "https://market.example", InstanceID: "instance-1", Alias: "public"},
			Item: mpapi.ResourceListItem{
				RegistryID: "registry-1", RegistrySlug: "tools", Kind: kind, Name: name,
				Revision: "rev-9", ContentDigest: "sha256:" + strings.Repeat("a", 64),
				Availability: availability, Description: "discovered " + name,
			},
		},
	}
}

func enterDetail(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	updated, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return updated.(Model), cmd
}

func installedMarketplaceRow(kind ir.ResourceKind, name, path string) row {
	return row{Artifact: resolver.ResolvedArtifact{
		Entry:                 catalog.Entry{Kind: kind, Name: name, Path: path},
		IsMarketplace:         true,
		MarketplaceURL:        "https://market.example",
		MarketplaceInstanceID: "instance-1",
		MarketplaceRegistryID: "registry-1",
	}}
}
