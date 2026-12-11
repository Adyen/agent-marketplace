package tui

import (
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"testing"
)

// spec: session-navigation/ranked-search-within-sections
func TestFuzzySearchRanksWithinLeafInSingleView(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{
		mkRow("alpha-deploy", withGlobal, withRegistry("sec.git", "security")),
		mkRow("deploy", withGlobal, withRegistry("sec.git", "security")),
	}
	m.filter = "dep"
	m.recomputeView()
	if got := artifactNames(m.flatItems); !namesEqual(got, []string{"deploy", "alpha-deploy"}) {
		t.Fatalf("fuzzy order = %v, want %v", got, []string{"deploy", "alpha-deploy"})
	}
}

// spec: session-navigation/clear-and-refresh
func TestFuzzySearchRemoteArrivalKeepsSelectionAnchor(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{
		mkRow("alpha-deploy", withGlobal, withRegistry("sec.git", "security")),
		mkRow("deploy", withGlobal, withRegistry("sec.git", "security")),
	}
	m.authoritativeRows = append([]row(nil), m.rows...)
	m.filter = "dep"
	m.recomputeView()
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact && it.Row.Artifact.Name == "deploy" {
			m.cursor = i
		}
	}

	endpoint := config.MarketplaceEntry{URL: "https://market.example", InstanceID: "market"}
	m.applyDiscovery("dep", []marketplace.DiscoveryOutcome{{
		Endpoint: endpoint,
		Items: []mpapi.ResourceListItem{{
			RegistryID:   "registry",
			Kind:         "skill",
			Name:         "dep-remote",
			Availability: mpapi.AvailabilityAvailable,
		}},
	}})

	sel, ok := m.selectedRow()
	if !ok || sel.Artifact.Name != "deploy" {
		name := ""
		if ok {
			name = sel.Artifact.Name
		}
		t.Fatalf("remote result arrival must keep the selection anchored to deploy, got %q", name)
	}
	if got := artifactNames(m.flatItems); len(got) == 0 || got[0] == "alpha-deploy" {
		t.Fatalf("ranked order should place scored matches ahead of weaker ones, got %v", got)
	}
}
