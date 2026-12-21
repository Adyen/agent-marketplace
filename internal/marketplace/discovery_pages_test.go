package marketplace

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/internal/config"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
)

// spec: tui-startup/first-page-stays-usable-during-a-larger-continuation
// spec: tui-startup/interrupted-continuation-cannot-replace-accepted-inventory
func TestDiscoveryBrowseContinuation(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	items := make([]mpapi.ResourceListItem, 520)
	for i := range items {
		items[i] = mpapi.ResourceListItem{
			RegistryID: "tools", RegistrySlug: "tools", Kind: "skill", Name: fmt.Sprintf("skill-%03d", i),
			Revision: digest, ContentDigest: digest, Availability: mpapi.AvailabilityAvailable,
		}
	}
	for _, tc := range []struct {
		mode    string
		offsets []int
		count   int
	}{
		{"complete", []int{0, 50}, 520},
		{"short", []int{0, 50, 67}, 520},
		{"overlap", []int{0, 50}, 519},
		{"failed", []int{0, 50}, 50},
		{"oversized", []int{0, 50}, 50},
		{"cancelled", []int{0, 50}, 50},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			requests := make(chan SearchRequest, len(items))
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/.well-known/agent-marketplace.json":
					_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("test-marketplace", "http://"+r.Host))
				case "/api/v1/search":
					q := r.URL.Query()
					offset, _ := strconv.Atoi(q.Get("offset"))
					limit, _ := strconv.Atoi(q.Get("limit"))
					requests <- SearchRequest{Offset: offset, Limit: limit, Query: q.Get("q"), Kind: q.Get("kind")}
					start, end := offset, min(offset+limit, len(items))
					if offset == 50 && q.Get("q") == "" && q.Get("kind") == "" {
						select {
						case <-release:
						case <-r.Context().Done():
							return
						}
						switch tc.mode {
						case "short":
							end = min(end, offset+17)
						case "overlap":
							start--
							end--
						case "failed":
							http.Error(w, "fixture unavailable", http.StatusInternalServerError)
							return
						case "oversized":
							w.Header().Set("Content-Length", strconv.Itoa(65<<20))
							w.WriteHeader(http.StatusOK)
							return
						}
					}
					_ = json.NewEncoder(w).Encode(SearchResponse{Items: items[start:end], Total: len(items), Offset: offset, Limit: limit})
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ec := config.EffectiveConfig{Merged: &config.Config{Marketplaces: []config.MarketplaceEntry{{
				URL: srv.URL, InstanceID: "test-marketplace",
			}}}}
			options := DiscoveryOptions{Cache: NewDiscoveryCache(t.TempDir())}
			updates, err := DiscoverUpdates(ctx, ec, "", options)
			if err != nil {
				t.Fatal(err)
			}
			first := <-updates
			if len(first) != 1 || !reflect.DeepEqual(first[0].Items, items[:50]) || !first[0].Truncated {
				t.Fatalf("first update did not publish exactly the first 50 rows: %+v", first)
			}
			var continuation SearchRequest
			initial := <-requests
			select {
			case continuation = <-requests:
			case <-ctx.Done():
				t.Fatal("continuation was never requested")
			}
			if tc.mode == "cancelled" {
				cancel()
			} else {
				close(release)
			}
			last := first
			for update := range updates {
				last = update
			}
			if !reflect.DeepEqual(last[0].Items, items[:tc.count]) {
				t.Errorf("final row count = %d, want %d with original order", len(last[0].Items), tc.count)
			}
			if tc.mode == "failed" || tc.mode == "oversized" {
				if last[0].Err == nil || !last[0].Truncated {
					t.Error("interrupted continuation lost its error or partial marker")
				}
			}
			if tc.mode == "overlap" && (last[0].Total != len(items) || !last[0].Truncated ||
				last[0].Err == nil || !strings.Contains(last[0].Err.Error(), "fewer distinct resources than reported total")) {
				t.Errorf("overlap must report partial progress: total=%d truncated=%t err=%v", last[0].Total, last[0].Truncated, last[0].Err)
			}
			if initial.Limit != 50 || continuation.Limit <= 50 || continuation.Limit > 1000 {
				t.Errorf("browse limits = %d then %d, want 50 then (50,1000]", initial.Limit, continuation.Limit)
			}
			offsets := []int{initial.Offset, continuation.Offset}
			for len(requests) > 0 {
				offsets = append(offsets, (<-requests).Offset)
			}
			if !slices.Equal(offsets, tc.offsets) {
				t.Errorf("request offsets = %v, want %v", offsets, tc.offsets)
			}
			if tc.mode != "complete" {
				return
			}
			for _, query := range []string{"", "skill"} {
				updates, err := DiscoverUpdates(ctx, ec, query, options)
				if err != nil {
					t.Fatal(err)
				}
				got := <-updates
				for range updates {
				}
				if len(got) != 1 {
					t.Fatalf("outcomes = %d, want 1", len(got))
				}
				if query == "" {
					if !reflect.DeepEqual(got[0].Items, items) || got[0].CacheState != DiscoveryCacheFresh || len(requests) != 0 {
						t.Error("warm browse did not reuse the complete inventory without requests")
					}
				} else if len(got[0].Items) != 50 || len(requests) != 1 {
					t.Error("interactive search did not return one 50-row page")
				} else if request := <-requests; request.Query != query || request.Limit != 50 || request.Offset != 0 {
					t.Errorf("interactive search request = %+v", request)
				}
			}
		})
	}
}
