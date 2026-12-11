package localapi

import (
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/session"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// spec: gui-shell/superseded-marketplace-browse-cannot-replace-current-results
func TestUserAPIBrowseIsCanceledOnClose(t *testing.T) {
	api, _, _ := newUserAPI(t, session.DependencyLifecycle{})
	const instanceID = "browse-close-instance"
	pageTwoStarted := make(chan struct{}, 1)
	pageTwoCanceled := make(chan struct{})
	var canceledOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/agent-marketplace.json" {
			_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown(instanceID, "http://"+r.Host))
			return
		}
		if r.URL.Path != "/api/v1/search" {
			http.NotFound(w, r)
			return
		}
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if offset == 0 {
			_ = json.NewEncoder(w).Encode(marketplace.SearchResponse{
				Items: []mpapi.ResourceListItem{{
					RegistryID: "tools", RegistrySlug: "tools", Kind: "skill", Name: "browse-first",
					Revision: "sha256:" + strings.Repeat("a", 64), ContentDigest: "sha256:" + strings.Repeat("a", 64),
					Availability: mpapi.AvailabilityAvailable,
				}},
				Total: 2, Offset: 0, Limit: marketplace.DiscoveryPageLimit,
			})
			return
		}
		select {
		case pageTwoStarted <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		canceledOnce.Do(func() { close(pageTwoCanceled) })
	}))
	t.Cleanup(func() {
		api.Close()
		server.Close()
	})

	events := prepareDiscoveryAPISession(t, api, &config.Config{Marketplaces: []config.MarketplaceEntry{{
		URL: server.URL, InstanceID: instanceID, Alias: "browse",
	}}}, nil)
	nextTestDiscovery(t, events, func(payload testDiscoveryPayload) bool {
		return payload.RequestID == 0 && payload.Query == "" && containsRowName(payload.Rows, "browse-first")
	})
	select {
	case <-pageTwoStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("browse did not reach its held later page")
	}

	closed := make(chan struct{})
	go func() {
		api.Close()
		close(closed)
	}()
	select {
	case <-pageTwoCanceled:
	case <-time.After(5 * time.Second):
		t.Fatal("API close did not cancel the pending browse page")
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("API close waited on a leaked browse worker")
	}
}

func containsRowName(rows []rowDTO, name string) bool {
	for _, row := range rows {
		if row.Name == name {
			return true
		}
	}
	return false
}

func prepareDiscoveryAPISession(t *testing.T, api *API, merged *config.Config, provisional []session.Row) <-chan sessionEvent {
	t.Helper()
	api.mu.Lock()
	api.started = true
	generation := api.beginSnapshotLocked()
	api.mu.Unlock()
	events := streamEvents(t, api)
	if provisional != nil {
		provisionalSnapshot := api.deliverSnapshot(generation, session.Snapshot{
			Generation: generation, Stage: session.SnapshotStageConfig,
			ProvisionalCfg: &config.Config{}, ProvisionalRows: provisional,
		})
		if provisionalSnapshot == nil {
			t.Fatal("provisional snapshot was rejected")
		}
		if provisionalSnapshot.DiscoveryEnabled || len(provisionalSnapshot.DiscoveryHealth) != 0 || provisionalSnapshot.DiscoveryQuery != "" || provisionalSnapshot.DiscoveryRequestID != 0 || provisionalSnapshot.DiscoverySequence != 0 || provisionalSnapshot.DiscoveryLoading {
			t.Fatalf("provisional snapshot published discovery state: %+v", provisionalSnapshot)
		}
	}
	if api.deliverSnapshot(generation, session.Snapshot{Generation: generation, Stage: session.SnapshotStageConfig, MergedCfg: merged}) == nil {
		t.Fatal("validated config snapshot was rejected")
	}
	return events
}

type testDiscoveryHealth struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Total      int    `json:"total"`
	Truncated  bool   `json:"truncated"`
	CacheState string `json:"cacheState"`
	Message    string `json:"message"`
}

type testDiscoveryPayload struct {
	RequestID         uint64                `json:"requestId"`
	Query             string                `json:"query"`
	DiscoverySequence uint64                `json:"discoverySequence"`
	Rows              []rowDTO              `json:"rows"`
	Health            []testDiscoveryHealth `json:"health"`
	BrowseHealth      []testDiscoveryHealth `json:"browseHealth"`
	BrowseLoading     bool                  `json:"browseLoading"`
	Loading           bool                  `json:"loading"`
}

func nextTestDiscovery(t *testing.T, events <-chan sessionEvent, matches func(testDiscoveryPayload) bool) (sessionEvent, testDiscoveryPayload) {
	t.Helper()
	for {
		event := nextEvent(t, events)
		if event.Type != "discovery" {
			continue
		}
		payload := decodeTestDiscoveryPayload(t, event)
		if matches(payload) {
			return event, payload
		}
	}
}

func decodeTestDiscoveryPayload(t *testing.T, event sessionEvent) testDiscoveryPayload {
	t.Helper()
	data, err := json.Marshal(event.Payload)
	if err != nil {
		t.Fatal(err)
	}
	var payload testDiscoveryPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatal(err)
	}
	return payload
}
