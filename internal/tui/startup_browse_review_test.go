package tui

import (
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
)

// spec: tui-startup/superseded-browse-results-cannot-restore-removed-endpoints
func TestOlderManualReloadCannotSupersedeNewerSnapshot(t *testing.T) {
	m := newTestModel()
	older := m.beginRequest(requestSnapshot)
	newer := m.beginRequest(requestSnapshot)

	updated, cmd := m.Update(reloadMsg(snapshotLoadedMsg{generation: older}))
	m = updated.(Model)
	if got := m.requests.Active(requestSnapshot); got != newer {
		t.Fatalf("stale reload replaced generation %d with %d", newer, got)
	}
	if cmd != nil || m.browseLoading || m.discoveryLoading {
		t.Fatalf("stale reload started Marketplace work: cmd=%t browse=%t search=%t", cmd != nil, m.browseLoading, m.discoveryLoading)
	}
}

// spec: tui-startup/interrupted-continuation-cannot-replace-accepted-inventory
func TestLateBrowsePageCannotRestoreRemovedEndpoint(t *testing.T) {
	m := newProvisionalStageModel()
	endpoint := config.MarketplaceEntry{URL: "https://market.example", InstanceID: "market", Alias: "public"}
	stages := make(chan snapshotLoadedMsg)
	close(stages)
	updated, _ := m.Update(snapshotLoadedMsg{stage: snapshotStageConfig, generation: m.requests.Active(requestSnapshot),
		mergedCfg: &config.Config{Marketplaces: []config.MarketplaceEntry{endpoint}}, stages: stages})
	m = updated.(Model)
	browse := m.requests.Active(requestBrowse)
	outcome := marketplace.DiscoveryOutcome{
		Endpoint: endpoint, Total: 2, Truncated: true,
		Items: []mpapi.ResourceListItem{tuiDiscoverySearchItem("registry", "skill", "remote-first", "first page")},
	}
	updated, _ = m.Update(discoveryLoadedMsg{generation: browse, sequence: 1, browse: true, outcomes: []marketplace.DiscoveryOutcome{outcome}})
	m = updated.(Model)
	if len(m.browseDiscoveryRows) != 1 || m.browseDiscoveryRows[0].Artifact.Name != "remote-first" {
		t.Fatal("first page was not accepted before reload")
	}

	generation := m.beginRequest(requestSnapshot)
	updated, _ = m.Update(reloadMsg(snapshotLoadedMsg{generation: generation, mergedCfg: &config.Config{},
		rows: []row{mkRow("local-after-reload", withGlobal)}, driftAssessment: driftReady}))
	m = updated.(Model)
	outcome.Items = append(outcome.Items, tuiDiscoverySearchItem("registry", "skill", "remote-late", "second page"))
	outcome.Truncated = false
	updated, _ = m.Update(discoveryLoadedMsg{generation: browse, sequence: 2, browse: true, done: true, outcomes: []marketplace.DiscoveryOutcome{outcome}})
	m = updated.(Model)
	if len(m.rows) != 1 || m.rows[0].Artifact.Name != "local-after-reload" || len(m.browseOutcomes) != 0 {
		t.Fatalf("late page changed reloaded inventory: rows=%v, outcomes=%v", m.rows, m.browseOutcomes)
	}
}
