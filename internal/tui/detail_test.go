package tui

import (
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	ansi "github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
)

// spec: tui-rendering/distinct-non-digest-revision-stays-visible
func TestRenderDetailPreservesHumanRevisionAndMalformedDigest(t *testing.T) {
	tests := []struct {
		name     string
		revision string
		digest   string
		display  string
	}{
		{
			name:     "human-readable revision",
			revision: "v1.2.0",
			digest:   "sha256:" + strings.Repeat("b", 64),
			display:  "sha256:bbbbbbbbbbbb…",
		},
		{
			name:     "malformed digest",
			revision: "release/2026.11",
			digest:   "sha256:" + strings.Repeat("c", 13),
			display:  "sha256:" + strings.Repeat("c", 13),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := marketplaceDiscoveryRow("skill", "review", mpapi.AvailabilityAvailable)
			r.MarketplaceDiscovery.Item.Revision = tc.revision
			r.MarketplaceDiscovery.Item.ContentDigest = tc.digest

			m := modelWithSelectedRow(t, r)
			m.width = 100
			out := ansi.Strip(renderDetail(m))

			if !strings.Contains(out, "Revision:") || !strings.Contains(out, tc.revision) {
				t.Fatalf("summary omitted distinct revision %q:\n%s", tc.revision, out)
			}
			if !strings.Contains(out, tc.display) {
				t.Fatalf("summary digest display missing %q:\n%s", tc.display, out)
			}
		})
	}
}
