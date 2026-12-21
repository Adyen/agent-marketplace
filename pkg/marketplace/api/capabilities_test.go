package api

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"slices"
	"testing"
)

// spec: marketplace-api/capabilities-document-declares-acquisition-modes-and-server-features
func TestDefaultCapabilitiesAdvertisesCatalogProjectionV1Alpha1(t *testing.T) {
	caps := DefaultCapabilities()
	if want := []string{"index-only", "mirror"}; !slices.Equal(caps.AcquisitionModes, want) {
		t.Errorf("AcquisitionModes = %v, want %v", caps.AcquisitionModes, want)
	}
	if !slices.Contains(caps.Features, "catalog-projection-v1alpha1") {
		t.Fatalf("Features %v does not advertise the catalog projection contract", caps.Features)
	}
}

// spec: marketplace-api/well-known-document-exposes-browser-templates-only-when-configured
func TestDefaultWellKnownAdvertisesBrowserTemplatesOnlyWhenConfigured(t *testing.T) {
	withoutBrowser := DefaultWellKnown("mp", "https://api.example")
	if withoutBrowser.BrowserBase != "" || withoutBrowser.BrowserLatestRoute != "" || withoutBrowser.BrowserExactRoute != "" {
		t.Fatalf("well-known without browser base = %+v, want no browser fields", withoutBrowser)
	}

	withBrowser := DefaultWellKnown("mp", "https://api.example", "https://market.example/")
	if withBrowser.BrowserBase != "https://market.example" ||
		withBrowser.BrowserLatestRoute != "https://market.example/r/{registry}/{kind}/{name}" ||
		withBrowser.BrowserExactRoute != "https://market.example/r/{registry}/{kind}/{name}/revisions/{revision}" {
		t.Fatalf("well-known with browser base = %+v", withBrowser)
	}
}

// spec: marketplace-api/selectable-resource-kinds
func TestIsMarketplaceKind(t *testing.T) {
	if want := []string{"skill", "command", "subagent", "hook", "mcpserver", "collection", "plugin"}; !slices.Equal(SupportedResourceKinds, want) {
		t.Fatalf("SupportedResourceKinds = %v, want %v", SupportedResourceKinds, want)
	}
	for _, kind := range SupportedResourceKinds {
		if !IsMarketplaceKind(kind) {
			t.Errorf("IsMarketplaceKind(%q) = false, want true", kind)
		}
	}
	for _, kind := range []string{"rule", "", "SKILL"} {
		if IsMarketplaceKind(kind) {
			t.Errorf("IsMarketplaceKind(%q) = true, want false", kind)
		}
	}
}

// spec: marketplace-api/bidirectional-kind-conversion
func TestKindIRConversion(t *testing.T) {
	pairs := []struct {
		kind string
		ir   ir.ResourceKind
	}{
		{"skill", ir.KindSkill},
		{"command", ir.KindCommand},
		{"subagent", ir.KindSubagent},
		{"hook", ir.KindHook},
		{"mcpserver", ir.KindMcpServer},
	}
	for _, p := range pairs {
		if got, ok := ToIR(p.kind); !ok || got != p.ir {
			t.Errorf("ToIR(%q) = %v, %v; want %v, true", p.kind, got, ok, p.ir)
		}
		if got := FromIR(p.ir); got != p.kind {
			t.Errorf("FromIR(%v) = %q, want %q", p.ir, got, p.kind)
		}
	}
	for _, kind := range []string{"collection", "adapter", "invented-app/mod", "rule", "", "Skill"} {
		if got, ok := ToIR(kind); ok {
			t.Errorf("ToIR(%q) = %v, true; want false", kind, got)
		}
	}
}
