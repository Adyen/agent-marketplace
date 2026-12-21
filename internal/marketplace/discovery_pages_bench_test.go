package marketplace

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
)

func BenchmarkMarketplaceReads(b *testing.B) {
	for _, size := range []int{50, 500, 2000} {
		b.Run(fmt.Sprintf("discovery/%d", size), func(b *testing.B) {
			items := make([]mpapi.ResourceListItem, size)
			digest := "sha256:" + strings.Repeat("a", 64)
			for i := range items {
				items[i] = mpapi.ResourceListItem{
					RegistryID: "tools", RegistrySlug: "tools", Kind: "skill", Name: fmt.Sprintf("skill-%04d", i),
					Revision: digest, ContentDigest: digest, Availability: mpapi.AvailabilityAvailable,
				}
			}
			var requests atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/.well-known/agent-marketplace.json":
					_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("test-marketplace", "http://"+r.Host))
				case "/api/v1/search":
					requests.Add(1)
					offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
					limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
					end := min(offset+limit, len(items))
					_ = json.NewEncoder(w).Encode(SearchResponse{Items: items[offset:end], Total: len(items), Limit: limit, Offset: offset})
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			cfg := config.EffectiveConfig{Merged: &config.Config{Marketplaces: []config.MarketplaceEntry{{URL: srv.URL, InstanceID: "test-marketplace"}}}}
			cache := NewDiscoveryCache(b.TempDir())
			b.ReportAllocs()
			for b.Loop() {
				updates, err := DiscoverUpdates(context.Background(), cfg, "", DiscoveryOptions{Cache: cache, Refresh: true})
				if err != nil {
					b.Fatal(err)
				}
				var last []DiscoveryOutcome
				for update := range updates {
					last = update
				}
				if len(last) != 1 || last[0].Err != nil || len(last[0].Items) != size {
					b.Fatalf("browse did not complete the %d-row inventory", size)
				}
			}
			b.ReportMetric(float64(requests.Load())/float64(b.N), "search-requests/op")
		})
	}
}
