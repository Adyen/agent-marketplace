package localapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/session"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const fixtureSkillBody = "---\nname: solo\ndescription: Solo skill\n---\n# Solo\n"

func writeFile(t testing.TB, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newFixture(t testing.TB) (ws pipeline.Workspace, home string) {
	t.Helper()
	ws, home, _ = newFixtureWithSource(t)
	return ws, home
}

func newFixtureWithSource(t testing.TB) (ws pipeline.Workspace, home, source string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("CODEX_HOME", t.TempDir())
	repo := t.TempDir()
	t.Chdir(repo)
	source = t.TempDir()
	writeFile(t, filepath.Join(source, "solo", "SKILL.md"), fixtureSkillBody)
	writeFile(t, filepath.Join(repo, ".agents", "config.yaml"),
		"apiVersion: agent-marketplace/v4\nharnesses: [devin]\nsources:\n  local: {directory: "+source+"}\nresources:\n  local: {all: true}\n")
	writeFile(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [devin]\n")
	config.SetTestOrganizationConfigPath(t, filepath.Join(t.TempDir(), "missing-org.yaml"))
	workspace, err := pipeline.NewWorkspace(repo, "")
	if err != nil {
		t.Fatal(err)
	}
	return workspace, home, source
}

func newAPI(t *testing.T, lifecycle session.DependencyLifecycle, gate *session.OperationGate) *API {
	t.Helper()
	ws, home := newFixture(t)
	api, err := New(context.Background(), ws, home, lifecycle, gate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.Close)
	return api
}

func authedRequest(t *testing.T, api *API, path, body string) *http.Request {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(http.MethodPost, path, reader)
	req.Header.Set("X-Agent-Marketplace-Token", api.Credential())
	return req
}

// spec: gui-local-api/a-credential-from-an-earlier-launch-is-invalid
func TestEarlierLaunchCredentialInvalid(t *testing.T) {
	earlier := newAPI(t, session.DependencyLifecycle{}, nil)
	current := newAPI(t, session.DependencyLifecycle{}, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/snapshot", nil)
	req.Header.Set("X-Agent-Marketplace-Token", earlier.Credential())
	recorder := httptest.NewRecorder()
	current.Handler().ServeHTTP(recorder, req)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", recorder.Code)
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != codeUnauthorized {
		t.Fatalf("code = %q, want %q", body.Code, codeUnauthorized)
	}
}

// spec: gui-local-api/socket-binds-only-to-loopback-at-an-ephemeral-port
func TestSocketBindsLoopbackEphemeral(t *testing.T) {
	api := newAPI(t, session.DependencyLifecycle{}, nil)
	loopback, err := api.ListenLoopback(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	host, port, err := net.SplitHostPort(strings.TrimPrefix(loopback.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		t.Fatalf("listener host %q is not loopback", host)
	}
	if port == "0" {
		t.Fatal("listener did not select an ephemeral port")
	}
	if err := loopback.Close(); err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", strings.TrimPrefix(loopback.URL, "http://"), 500*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatal("listener still reachable after Close")
	}
}

// spec: gui-local-api/non-loopback-host-or-foreign-origin-is-rejected
func TestSocketRejectsForeignHostAndOrigin(t *testing.T) {
	var calls atomic.Int32
	var reads atomic.Int32
	lifecycle := session.DependencyLifecycle{
		Sync: func(context.Context, pipeline.Workspace) (pipeline.SyncResult, error) {
			calls.Add(1)
			return pipeline.SyncResult{}, nil
		},
	}
	ws, home := newFixture(t)
	api, err := New(context.Background(), ws, home, lifecycle, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.Close)
	previousRepo := session.LoadRepoConfig
	session.LoadRepoConfig = func() (*config.Config, error) { reads.Add(1); return nil, nil }
	t.Cleanup(func() { session.LoadRepoConfig = previousRepo })
	loopback, err := api.ListenLoopback(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = loopback.Close() }()
	origin := loopback.URL

	configBefore, err := os.ReadFile(filepath.Join(ws.RepoRoot(), ".agents", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	post := func(host, token, originHeader string, extraOrigin []string) (int, string, http.Header) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, loopback.URL+"/api/actions", strings.NewReader(`{"action":"sync"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		if token != "" {
			req.Header.Set("X-Agent-Marketplace-Token", token)
		}
		if originHeader != "" {
			req.Header.Set("Origin", originHeader)
		}
		for _, extra := range extraOrigin {
			req.Header.Add("Origin", extra)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		var body struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(raw, &body)
		return resp.StatusCode, body.Code, resp.Header
	}

	address := strings.TrimPrefix(loopback.URL, "http://")
	for name, tc := range map[string]struct {
		host        string
		token       string
		origin      string
		extraOrigin []string
		status      int
		code        string
	}{
		"foreign origin":  {address, api.Credential(), "https://evil.example", nil, http.StatusForbidden, codeForbidden},
		"absent origin":   {address, api.Credential(), "", nil, http.StatusForbidden, codeForbidden},
		"null origin":     {address, api.Credential(), "null", nil, http.StatusForbidden, codeForbidden},
		"double origin":   {address, api.Credential(), origin, []string{origin}, http.StatusForbidden, codeForbidden},
		"foreign host":    {"example.com", api.Credential(), origin, nil, http.StatusForbidden, codeForbidden},
		"localhost alias": {"localhost" + address[strings.LastIndex(address, ":"):], api.Credential(), origin, nil, http.StatusForbidden, codeForbidden},
		"bad credential":  {address, strings.Repeat("11", 32), origin, nil, http.StatusUnauthorized, codeUnauthorized},
		"no credential":   {address, "", origin, nil, http.StatusUnauthorized, codeUnauthorized},
	} {
		status, code, headers := post(tc.host, tc.token, tc.origin, tc.extraOrigin)
		if status != tc.status || code != tc.code {
			t.Fatalf("%s: status=%d code=%q, want %d %q", name, status, code, tc.status, tc.code)
		}
		for header := range headers {
			if strings.HasPrefix(strings.ToLower(header), "access-control-") {
				t.Fatalf("%s: CORS header %q present", name, header)
			}
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("rejected requests ran %d lifecycle callbacks", calls.Load())
	}
	if reads.Load() != 0 {
		t.Fatalf("rejected requests triggered %d repo config reads", reads.Load())
	}
	configAfter, err := os.ReadFile(filepath.Join(ws.RepoRoot(), ".agents", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(configBefore, configAfter) {
		t.Fatal("rejected requests mutated the committed config")
	}
}

type blockingLifecycle struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newBlockingLifecycle(t testing.TB) *blockingLifecycle {
	l := &blockingLifecycle{entered: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(l.unblock)
	return l
}

func (l *blockingLifecycle) unblock() { l.once.Do(func() { close(l.release) }) }

func (l *blockingLifecycle) lifecycle() session.DependencyLifecycle {
	return session.DependencyLifecycle{
		Sync: func(ctx context.Context, _ pipeline.Workspace) (pipeline.SyncResult, error) {
			close(l.entered)
			pipeline.ObservePhase(ctx, pipeline.PhaseResolve)
			pipeline.ObservePhase(ctx, pipeline.PhaseMaterialize)
			<-l.release
			return pipeline.SyncResult{}, nil
		},
	}
}

// spec: gui-local-api/event-identity-preserves-order-and-generation
func TestStaleSnapshotDeliveryCannotOverwriteNewer(t *testing.T) {
	api := newAPI(t, session.DependencyLifecycle{}, nil)
	handler := api.Handler()

	handler.ServeHTTP(httptest.NewRecorder(), authedRequest(t, api, "/api/snapshot", ""))
	api.mu.Lock()
	current := api.current
	currentG := api.currentG
	api.mu.Unlock()
	if current == nil || currentG == 0 {
		t.Fatal("initial snapshot did not publish state")
	}

	var stale session.Snapshot
	stale.Generation = currentG - 1
	if delivered := api.deliverSnapshot(stale.Generation, stale); delivered != nil {
		t.Fatal("superseded generation overwrote current state")
	}
	api.mu.Lock()
	if api.current != current || api.currentG != currentG {
		api.mu.Unlock()
		t.Fatal("stale delivery replaced current state")
	}
	api.mu.Unlock()

	var foreign session.Snapshot
	if delivered := api.deliverSnapshot(currentG, foreign); delivered != nil {
		t.Fatal("foreign snapshot overwrote current state")
	}
}

// spec: gui-local-api/rows-from-distinct-sources-carry-distinct-identities
func TestRowSourceIdentityDistinguishesSources(t *testing.T) {
	base := session.Row{
		Artifact:       resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: ir.KindSkill, Name: "shared"}},
		RegistryURL:    "https://example.com/team.git",
		RegistryName:   "team",
		RegistryRef:    "main",
		EnabledProject: true,
	}
	otherRef := base
	otherRef.RegistryRef = "release"
	subpath := base
	subpath.RegistryPath = "plugins/a"
	local := session.Row{Artifact: base.Artifact, EnabledProject: true}
	hostile := base
	hostile.RegistryName = "team\x1b[31m"

	baseSource := rowPresentation(base).Source
	if got := rowPresentation(otherRef).Source; got.ID == baseSource.ID || got.Label != "team" {
		t.Fatalf("other ref source = %+v, base %+v", got, baseSource)
	}
	if got := rowPresentation(subpath).Source; got.ID == baseSource.ID || got.Label != "team / plugins/a" {
		t.Fatalf("subpath source = %+v, base %+v", got, baseSource)
	}
	if got := rowPresentation(local).Source; got.ID != "local" || got.Label != "(local)" {
		t.Fatalf("local source = %+v, want id local and label (local)", got)
	}
	if got := rowPresentation(hostile).Source; strings.ContainsRune(got.Label, '\x1b') || !strings.HasPrefix(got.Label, "team") {
		t.Fatalf("hostile source label = %q, want sanitized team label", got.Label)
	}
}

// spec: gui-local-api/installed-and-available-marketplace-rows-share-a-registry-label
func TestMarketplaceRowsShareRegistryLabel(t *testing.T) {
	api := &API{token: "registry-label-token"}
	endpoint := config.MarketplaceEntry{URL: "https://one.market.example/catalog", InstanceID: "market-one", Alias: "team-tools"}
	artifact := resolver.ResolvedArtifact{
		Entry:                 catalog.Entry{Kind: ir.KindSkill, Name: "review"},
		IsMarketplace:         true,
		MarketplaceURL:        endpoint.URL,
		MarketplaceInstanceID: endpoint.InstanceID,
		MarketplaceAlias:      endpoint.Alias,
	}
	installed := session.Row{
		Artifact:    artifact,
		RegistryURL: endpoint.URL,
		MarketplaceSelections: map[config.Source]session.MarketplaceSelection{
			config.UserPersonal: {Entry: endpoint, Pin: config.MarketplaceResourcePin{RegistrySlug: "tools"}},
		},
	}
	pending := session.Row{Artifact: artifact, PendingVerification: true, RegistryURL: endpoint.URL, MarketplaceRegistrySlug: "tools"}
	discovered := session.Row{
		Artifact:     artifact,
		IsAvailable:  true,
		RegistryURL:  endpoint.URL,
		RegistryName: session.MarketplaceRegistryLabel(endpoint, "tools"),
		MarketplaceDiscovery: &session.MarketplaceDiscovery{
			Endpoint: endpoint,
			Item: mpapi.ResourceListItem{
				RegistryID: "tools", RegistrySlug: "tools", Kind: "skill", Name: "review",
				Revision: "revision-one", ContentDigest: "digest-one",
			},
		},
	}
	unslugged := session.Row{Artifact: artifact, RegistryURL: endpoint.URL}

	type registryRow struct {
		ID       string `json:"id"`
		Registry string `json:"registry"`
		Source   struct {
			ID string `json:"id"`
		} `json:"source"`
	}
	present := func(row session.Row) registryRow {
		body, err := json.Marshal(api.resourceRowPresentation(row))
		if err != nil {
			t.Fatal(err)
		}
		var got registryRow
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	want := "team-tools/tools"
	for name, row := range map[string]session.Row{"installed": installed, "pending": pending, "discovered": discovered} {
		got := present(row)
		if got.Registry != want {
			t.Fatalf("%s registry = %q, want %q", name, got.Registry, want)
		}
		if got.Source.ID != present(installed).Source.ID {
			t.Fatalf("%s source identity changed: %q", name, got.Source.ID)
		}
	}
	if got := present(unslugged).Registry; got != "team-tools" {
		t.Fatalf("unslugged registry = %q, want endpoint alone", got)
	}
}

func TestUserOnlyResourceRowPresentationLimitsScopedActions(t *testing.T) {
	api := &API{userOnly: true}
	endpoint := config.MarketplaceEntry{URL: "https://market.example", InstanceID: "market-one"}
	row := session.Row{
		Artifact: resolver.ResolvedArtifact{
			Entry:         catalog.Entry{Kind: ir.KindSkill, Name: "toggle-grid"},
			IsMarketplace: true,
		},
		IsAvailable: true,
		MarketplaceDiscovery: &session.MarketplaceDiscovery{
			Endpoint: endpoint,
			Item: mpapi.ResourceListItem{
				RegistryID: "registry-one", RegistrySlug: "tools", Kind: "skill", Name: "toggle-grid",
				Revision: "revision-one", ContentDigest: "sha256:one", Availability: mpapi.AvailabilityAvailable,
			},
		},
	}
	if got := api.resourceRowPresentation(row).ResourceAction; got != session.UserMarketplaceActionInstall {
		t.Fatalf("ordinary Marketplace skill action = %q, want %q", got, session.UserMarketplaceActionInstall)
	}
	row.AdapterKind = "herdr-app/mod"
	row.MarketplaceDiscovery.Item.Kind = row.AdapterKind
	if got := api.resourceRowPresentation(row).ResourceAction; got != session.UserMarketplaceActionNone {
		t.Fatalf("scoped Marketplace resource action = %q, want %q", got, session.UserMarketplaceActionNone)
	}
}

// spec: gui-local-api/marketplace-source-association-distinguishes-equal-labels
func TestMarketplaceEndpointAssociationProjection(t *testing.T) {
	api := &API{token: "association-test-token"}
	endpoints := []config.MarketplaceEntry{
		{URL: "HTTPS://ONE.MARKET.EXAMPLE/catalog/", InstanceID: "market-one", Alias: "team-tools"},
		{URL: "https://two.market.example/catalog", InstanceID: "market-two", Alias: "team-tools"},
	}
	descriptions := make([]config.SourceDescription, len(endpoints))
	for i, endpoint := range endpoints {
		descriptions[i] = config.SourceDescription{
			Name: endpoint.Alias, Kind: config.V4SourceMarketplace, Location: endpoint.URL,
		}
	}
	sources := api.projectSources("user", descriptions, &config.Config{Marketplaces: endpoints})
	if len(sources) != len(endpoints) {
		t.Fatalf("projected Marketplace sources = %d, want %d", len(sources), len(endpoints))
	}

	type rowSource struct {
		ID            string `json:"id"`
		Label         string `json:"label"`
		AssociationID string `json:"associationId"`
	}
	type projectedRow struct {
		Source rowSource `json:"source"`
	}
	rowFor := func(endpoint config.MarketplaceEntry) session.Row {
		return session.Row{
			Artifact: resolver.ResolvedArtifact{
				Entry:                 catalog.Entry{Kind: ir.KindSkill, Name: "review"},
				IsMarketplace:         true,
				MarketplaceURL:        endpoint.URL,
				MarketplaceInstanceID: endpoint.InstanceID,
			},
			RegistryURL:  endpoint.URL,
			RegistryName: "team-tools",
			MarketplaceDiscovery: &session.MarketplaceDiscovery{
				Endpoint: endpoint,
				Item: mpapi.ResourceListItem{
					RegistryID: "tools", Kind: "skill", Name: "review",
					Revision: "revision-one", ContentDigest: "digest-one",
				},
			},
		}
	}

	for i, endpoint := range endpoints {
		row := api.resourceRowPresentation(rowFor(endpoint))
		body, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		var got projectedRow
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		canonical := "https://one.market.example/catalog\x00market-one"
		if i == 1 {
			canonical = "https://two.market.example/catalog\x00market-two"
		}
		mac := hmac.New(sha256.New, []byte(api.token))
		_, _ = mac.Write([]byte("marketplace-source\x00" + canonical))
		want := "marketplace:" + hex.EncodeToString(mac.Sum(nil))
		if got.Source.AssociationID != want || sources[i].RowSourceID != want {
			t.Fatalf("source association row=%q configuration=%q, want %q", got.Source.AssociationID, sources[i].RowSourceID, want)
		}
		if got.Source.ID != session.RegistryIdentityKey(endpoint.URL, "", "") || got.Source.Label != "team-tools" {
			t.Fatalf("Marketplace grouping changed: source=%+v", got.Source)
		}
		if strings.Contains(got.Source.AssociationID, endpoint.URL) || !strings.HasPrefix(got.Source.AssociationID, "marketplace:") {
			t.Fatalf("association exposed endpoint data or lacked its namespace: %q", got.Source.AssociationID)
		}
	}
	if sources[0].RowSourceID == sources[1].RowSourceID {
		t.Fatal("equal Marketplace labels shared an endpoint association")
	}

	verifiedArtifact := rowFor(endpoints[0])
	verifiedArtifact.MarketplaceDiscovery = nil
	verifiedArtifactDTO := api.resourceRowPresentation(verifiedArtifact)
	artifactBody, err := json.Marshal(verifiedArtifactDTO)
	if err != nil {
		t.Fatal(err)
	}
	var verifiedArtifactRow projectedRow
	if err := json.Unmarshal(artifactBody, &verifiedArtifactRow); err != nil {
		t.Fatal(err)
	}
	if verifiedArtifactRow.Source.AssociationID != sources[0].RowSourceID {
		t.Fatalf("verified Marketplace artifact association = %q, want %q", verifiedArtifactRow.Source.AssociationID, sources[0].RowSourceID)
	}

	for _, test := range []struct {
		name     string
		endpoint config.MarketplaceEntry
		pending  bool
	}{
		{name: "missing instance", endpoint: config.MarketplaceEntry{URL: "https://one.market.example"}},
		{name: "malformed endpoint identity", endpoint: config.MarketplaceEntry{URL: "https://one.market.example/%2f", InstanceID: "market-one"}},
		{name: "malformed instance", endpoint: config.MarketplaceEntry{URL: "https://one.market.example", InstanceID: "market/one"}},
		{name: "redacted endpoint", endpoint: config.MarketplaceEntry{URL: "https://user:secret@one.market.example/catalog?token=private", InstanceID: "market-one"}},
		{name: "provisional row", endpoint: endpoints[0], pending: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			row := rowFor(test.endpoint)
			row.PendingVerification = test.pending
			body, err := json.Marshal(api.resourceRowPresentation(row))
			if err != nil {
				t.Fatal(err)
			}
			var got projectedRow
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			if got.Source.AssociationID != "" {
				t.Fatalf("unverified source association = %q, want none", got.Source.AssociationID)
			}
			var sourceOnly struct {
				Source map[string]any `json:"source"`
			}
			if err := json.Unmarshal(body, &sourceOnly); err != nil {
				t.Fatal(err)
			}
			if _, exposed := sourceOnly.Source["associationId"]; exposed {
				t.Fatalf("unverified identity serialized associationId: %s", body)
			}
		})
	}
}

// spec: gui-local-api/requests-without-the-launch-credential-are-rejected
func TestAPICloseStopsListenerAndRejectsRequests(t *testing.T) {
	ws, home := newFixture(t)
	api, err := New(context.Background(), ws, home, session.DependencyLifecycle{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	loopback, err := api.ListenLoopback(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	handler := api.Handler()
	handler.ServeHTTP(httptest.NewRecorder(), authedRequest(t, api, "/api/snapshot", ""))

	api.Close()
	t.Cleanup(api.Close)

	conn, err := net.DialTimeout("tcp", strings.TrimPrefix(loopback.URL, "http://"), 500*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatal("listener still reachable after API.Close")
	}
	if _, err := api.ListenLoopback(context.Background()); err == nil {
		t.Fatal("ListenLoopback succeeded after API.Close")
	}
	for _, path := range []string{"/api/snapshot", "/api/events", "/api/actions"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, authedRequest(t, api, path, `{"action":"sync"}`))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s after close: status = %d, want 503", path, recorder.Code)
		}
		var body struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Code != "localapi.closed" {
			t.Fatalf("%s after close: code = %q, want %q", path, body.Code, "localapi.closed")
		}
	}
}

// spec: gui-local-api/concurrent-mutation-is-rejected-as-busy
func TestCanceledRequestLeavesOperationGuarded(t *testing.T) {
	blocked := newBlockingLifecycle(t)
	api := newAPI(t, blocked.lifecycle(), nil)
	handler := api.Handler()
	handler.ServeHTTP(httptest.NewRecorder(), authedRequest(t, api, "/api/snapshot", ""))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authedRequest(t, api, "/api/actions", `{"action":"sync"}`))
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("sync status = %d, want 202; body %s", recorder.Code, recorder.Body.String())
	}
	<-blocked.entered

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	canceled := authedRequest(t, api, "/api/snapshot", "").WithContext(ctx)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, canceled)
	if recorder.Code != http.StatusOK {
		t.Fatalf("canceled busy-read status = %d, want 200", recorder.Code)
	}
	if _, _, active := api.gate.Active(); !active {
		t.Fatal("canceled request released the operation guard")
	}
	blocked.unblock()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, active := api.gate.Active(); !active {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("gate still held after the blocked callback finished")
}

// spec: gui-local-api/configuration-stage-reports-target-harnesses
func TestConfigStageSnapshotPresentsTargetHarnesses(t *testing.T) {
	api := &API{}
	body, err := json.Marshal(api.snapshotPresentationLocked(session.Snapshot{
		Stage:           session.SnapshotStageConfig,
		TargetHarnesses: []hcc.Target{"devin", "claude"},
	}, nil))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Stage     string   `json:"stage"`
		Harnesses []string `json:"harnesses"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Stage != "config" {
		t.Fatalf("stage = %q, want config", got.Stage)
	}
	if strings.Join(got.Harnesses, ",") != "devin,claude" {
		t.Fatalf("config-stage harnesses = %v, want [devin claude]", got.Harnesses)
	}
}

// spec: gui-local-api/resource-notifications-name-action-and-resource
// spec: gui-local-api/configuration-and-lifecycle-notifications-name-what-changed
func TestOperationOutcomeNotificationWording(t *testing.T) {
	displayName := "Example resource"
	subjects := []struct {
		name, kind string
		subject    operationSubject
		success    string
		failure    string
	}{
		{name: "sync", kind: "sync", success: "Sync complete", failure: "Sync failed"},
		{name: "update", kind: "update", success: "Update complete", failure: "Update failed"},
		{name: "targets", kind: "targets", success: "Harness targets saved", failure: "Couldn't save harness targets"},
		{name: "source add", kind: "mutation", subject: sourceOperationSubject("add-source"), success: "Source added", failure: "Couldn't add source"},
		{name: "source remove", kind: "mutation", subject: sourceOperationSubject("remove-source"), success: "Source removed", failure: "Couldn't remove source"},
		{name: "configuration", kind: "mutation", subject: operationSubject{success: "Configuration saved", failure: "Couldn't save configuration"}, success: "Configuration saved", failure: "Couldn't save configuration"},
		{name: "resource install", kind: "mutation", subject: resourceActionSubject(session.UserMarketplaceActionInstall, displayName), success: "Installed " + displayName, failure: "Couldn't install " + displayName},
		{name: "resource remove", kind: "mutation", subject: resourceActionSubject(session.UserMarketplaceActionRemove, displayName), success: "Uninstalled " + displayName, failure: "Couldn't uninstall " + displayName},
		{name: "resource exclude", kind: "mutation", subject: resourceActionSubject(session.UserMarketplaceActionExclude, displayName), success: "Excluded " + displayName, failure: "Couldn't exclude " + displayName},
		{name: "resource restore", kind: "mutation", subject: resourceActionSubject(session.UserMarketplaceActionRestore, displayName), success: "Restored " + displayName, failure: "Couldn't restore " + displayName},
	}
	outcomes := []struct {
		name, severity, outcome string
		warnings                int
		failed                  bool
		message                 func(success, failure string) string
	}{
		{name: "success", severity: "info", outcome: "success", message: func(success, _ string) string { return success }},
		{name: "warning", severity: "warning", outcome: "warning", warnings: 2, message: func(success, _ string) string { return success + " with 2 warning(s)" }},
		{name: "failure", severity: "error", outcome: "failure", failed: true, message: func(_, failure string) string { return failure }},
		{name: "failure with warnings", severity: "error", outcome: "failure", warnings: 2, failed: true, message: func(_, failure string) string { return failure }},
	}
	for _, subject := range subjects {
		t.Run(subject.name, func(t *testing.T) {
			for _, outcome := range outcomes {
				t.Run(outcome.name, func(t *testing.T) {
					got := operationOutcomeNotification(subject.kind, subject.subject, outcome.warnings, outcome.failed)
					wantMessage := outcome.message(subject.success, subject.failure)
					if got.Severity != outcome.severity || got.Outcome != outcome.outcome || got.Message != wantMessage {
						t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", got.Severity, got.Outcome, got.Message, outcome.severity, outcome.outcome, wantMessage)
					}
					if strings.Contains(strings.ToLower(got.Message), "mutation") {
						t.Fatalf("notification contains an internal operation name: %q", got.Message)
					}
				})
			}
		})
	}
}
