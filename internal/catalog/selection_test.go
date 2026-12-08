package catalog

import (
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

// spec: target-profile-place/mixed-source-omits-adapter-scoped-selections-from-harness-catalog-resolution
func TestSelectedResourcesIgnoresAdapterScopedDecisions(t *testing.T) {
	entry := config.RegistryEntry{
		V4Decisions: []config.V4SelectionDecision{
			{
				Action: config.V4SelectionExplicit,
				Request: &config.V4ResourceRequest{
					Locator: "skill/keep",
					Kind:    "skill",
					Name:    "keep",
				},
			},
			{
				Action: config.V4SelectionExplicit,
				Request: &config.V4ResourceRequest{
					Locator: "herdr-app.mod/cc-cat",
					Kind:    "herdr-app.mod",
					Name:    "cc-cat",
				},
			},
			{
				Action: config.V4SelectionExplicit,
				Request: &config.V4ResourceRequest{
					Locator: "herdr-app.layout/alex",
					Kind:    "herdr-app.layout",
					Name:    "alex",
				},
			},
			{
				Action: config.V4SelectionExplicit,
				Request: &config.V4ResourceRequest{
					Locator: "adapter/herdr-app",
					Kind:    "adapter",
					Name:    "herdr-app",
				},
			},
		},
	}

	got := SelectedResources(entry, []Entry{
		{Kind: ir.KindSkill, Name: "keep"},
		{Kind: ir.KindSkill, Name: "other"},
	})
	if len(got) != 1 || got[0].Kind != ir.KindSkill || got[0].Name != "keep" {
		t.Fatalf("SelectedResources() = %+v, want only skill/keep", got)
	}
}
