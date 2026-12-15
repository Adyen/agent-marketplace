package tui

import (
	"context"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/session"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// spec: session-rendering-safety/hostile-text-is-inert
func TestHostileMarketplaceDiscoveryRenderingUsesTerminalSanitizer(t *testing.T) {
	m := newTestModel()
	m.loading = false
	m.width, m.height = 80, 20
	hostile := "remote\x1b]52;c;c2VjcmV0\a\u202e\nname"
	m.applyBrowseDiscovery([]marketplace.DiscoveryOutcome{{Endpoint: config.MarketplaceEntry{URL: "https://market.example", InstanceID: "market", Alias: hostile}, Items: []mpapi.ResourceListItem{{RegistryID: "registry", RegistrySlug: hostile, Kind: "skill", Name: hostile, Description: hostile, Availability: mpapi.AvailabilityAvailable}}}})
	output := m.View().Content
	if strings.Contains(output, "\x1b]52;") || strings.ContainsAny(output, "\a\u202e") || strings.Contains(output, "\nname") {
		t.Fatalf("hostile discovery data reached terminal output: %q", output)
	}
	if !strings.Contains(output, `\x1B`) {
		t.Fatalf("sanitized evidence missing from output: %q", output)
	}
}

// spec: tui-navigation/superseded-kind-search-cannot-replace-current-results
func TestSupersededKindDiscoveryCannotReplaceSearchOrBrowseInventory(t *testing.T) {
	for _, mode := range []string{"changed", "cleared"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("XDG_CACHE_HOME", t.TempDir())
			entered := make(chan struct{}, 1)
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/.well-known/agent-marketplace.json":
					_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("held-kind-market", "https://example.com", "https://example.com"))
				case "/api/v1/search":
					if r.URL.Query().Get("kind") == "mcpserver" {
						entered <- struct{}{}
						<-release
						_ = json.NewEncoder(w).Encode(marketplace.SearchResponse{Items: []mpapi.ResourceListItem{tuiDiscoverySearchItem("registry", "mcpserver", "late-opaque", "held result")}, Total: 1, Offset: 0, Limit: marketplace.DiscoveryPageLimit})
						return
					}
					_ = json.NewEncoder(w).Encode(marketplace.SearchResponse{Items: []mpapi.ResourceListItem{}, Total: 0, Offset: 0, Limit: marketplace.DiscoveryPageLimit})
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			endpoint := config.MarketplaceEntry{URL: server.URL, InstanceID: "held-kind-market", Alias: "held"}
			cfg := &config.Config{Marketplaces: []config.MarketplaceEntry{endpoint}}
			browseItem := tuiDiscoverySearchItem("registry", "mcpserver", "browse-opaque", "browse inventory")
			local := mkRow("local-mcp", withAvailable, withRegistry("local", "local"))
			m := newTestModel()
			m.mergedCfg = cfg
			m.authoritativeRows = []row{local}
			m.rows = []row{local}
			m.applyBrowseDiscovery([]marketplace.DiscoveryOutcome{{Endpoint: endpoint, Items: []mpapi.ResourceListItem{browseItem}, Total: 1}})
			m.currentFoldState()["status:available"] = true
			m.filter = "mcp"
			m.recomputeView()
			oldGeneration := m.beginRequest(requestDiscovery)
			m.discoveryLoading = true
			messages := make(chan discoveryLoadedMsg, 1)
			go func() {
				messages <- loadMarketplaceDiscovery(context.Background(), cfg, "mcp", oldGeneration)().(discoveryLoadedMsg)
			}()
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				t.Fatal("Marketplace kind page was not held")
			}
			if got := artifactNames(m.flatItems); !namesEqual(got, []string{"local-mcp", "browse-opaque"}) {
				t.Fatalf("local filtering blocked or changed while kind page was held: %v", got)
			}
			browseNames := []string{m.browseDiscoveryRows[0].Artifact.Name}

			var expectedFilter string
			if mode == "changed" {
				expectedFilter = "command"
				m.filter = expectedFilter
				m.recomputeView()
				m.beginMarketplaceDiscovery(expectedFilter, true)
			} else {
				m.filter = "no-such-resource"
				m.recomputeView()
				if len(artifactNames(m.flatItems)) != 0 {
					t.Fatalf("no-match query left visible resources: %v", artifactNames(m.flatItems))
				}
				updated, _ := m.clearSearch()
				m = updated.(Model)
				if !m.currentFoldState()["status:available"] {
					t.Fatal("clearing search did not restore the saved browse fold")
				}
			}
			selected := m.selectionKey()
			close(release)
			msg := <-messages
			updated, _ := m.Update(msg)
			m = updated.(Model)
			if m.filter != expectedFilter || m.selectionKey() != selected {
				t.Fatalf("late completion changed query/selection: filter=%q selection=%q, want %q/%q", m.filter, m.selectionKey(), expectedFilter, selected)
			}
			if len(m.browseDiscoveryRows) != 1 || m.browseDiscoveryRows[0].Artifact.Name != browseNames[0] {
				t.Fatalf("late completion changed browse inventory: %#v", m.browseDiscoveryRows)
			}
			if slices.ContainsFunc(m.discoveryRows, func(candidate row) bool { return candidate.Artifact.Name == "late-opaque" }) {
				t.Fatalf("late completion entered the current search inventory: %#v", m.discoveryRows)
			}
			if m.cursor < 0 || (len(m.flatItems) > 0 && m.cursor >= len(m.flatItems)) {
				t.Fatalf("search left unsafe cursor %d for %d items", m.cursor, len(m.flatItems))
			}
			if mode == "cleared" && m.filter != "" {
				t.Fatalf("clear restored filter %q, want empty", m.filter)
			}
		})
	}
}

func tuiDiscoverySearchItem(registryID, kind, name, description string) mpapi.ResourceListItem {
	digest := "sha256:" + strings.Repeat("a", 64)
	return mpapi.ResourceListItem{RegistryID: registryID, RegistrySlug: registryID, Kind: kind, Name: name, Revision: digest, ContentDigest: digest, Description: description, Availability: mpapi.AvailabilityAvailable}
}

// spec: tui-navigation/browse-search-and-toggle-a-marketplace-adapter-resource-from-the-tui
func TestDisplayDiscoveryRowsPreservesBrowseInventory(t *testing.T) {
	endpoint := config.MarketplaceEntry{URL: "https://market.example", InstanceID: "market", Alias: "market"}
	items := []mpapi.ResourceListItem{
		tuiDiscoverySearchItem("registry", "adapter", "herdr-app", "adapter profile"),
		tuiDiscoverySearchItem("registry", "herdr-app/mod", "pane-switcher", "scoped resource"),
		tuiDiscoverySearchItem("registry", "skill", "doc-writer", "a skill"),
	}
	browse := session.DiscoveryRows([]marketplace.DiscoveryOutcome{{Endpoint: endpoint, Items: items}})
	if len(browse) != 3 {
		t.Fatalf("browse rows = %d, want 3", len(browse))
	}
	m := Model{browseDiscoveryRows: browse}
	m.adapterResources = []pipeline.AdapterResourceListing{{
		Kind: "herdr-app/mod", Name: "pane-switcher", Source: "market", Selected: true,
		Marketplace: &endpoint,
		Pin:         &config.MarketplaceResourcePin{RegistryID: "registry", Kind: "herdr-app/mod", Name: "pane-switcher"},
	}}

	rowKeys := func(rows []row) []string {
		keys := make([]string, 0, len(rows))
		for _, r := range rows {
			keys = append(keys, rowKey(r))
		}
		return keys
	}
	savedKeys := rowKeys(m.browseDiscoveryRows)

	first := rowKeys(m.displayDiscoveryRows())
	second := rowKeys(m.displayDiscoveryRows())
	if !slices.Equal(first, second) {
		t.Fatalf("repeated display diverged: first %v, second %v", first, second)
	}
	if len(first) != 2 || first[0] != savedKeys[0] || first[1] != savedKeys[2] {
		t.Fatalf("displayed rows = %v, want adapter and skill of %v", first, savedKeys)
	}
	if got := rowKeys(m.browseDiscoveryRows); !slices.Equal(got, savedKeys) {
		t.Fatalf("browse inventory mutated: got %v, want %v", got, savedKeys)
	}

	m.adapterResources = nil
	if got := rowKeys(m.displayDiscoveryRows()); !slices.Equal(got, savedKeys) {
		t.Fatalf("cleared selection did not restore browse inventory: got %v, want %v", got, savedKeys)
	}
}
