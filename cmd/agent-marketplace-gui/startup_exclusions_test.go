package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/session"
	startupfixture "github.com/Adyen/agent-marketplace/internal/testutil/marketplace/startup"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type work50HostRow struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Kind                string   `json:"kind"`
	Registry            string   `json:"registry"`
	Scope               string   `json:"scope"`
	Required            bool     `json:"required"`
	Checked             bool     `json:"checked"`
	PendingVerification bool     `json:"pendingVerification"`
	HarnessOverride     bool     `json:"harnessOverride"`
	Harnesses           []string `json:"harnesses"`
	Status              string   `json:"status"`
	Group               string   `json:"group"`
	ResourceAction      string   `json:"resourceAction"`
}

type work50HostGroup struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type work50HostEvent struct {
	Type       string `json:"type"`
	Sequence   uint64 `json:"sequence"`
	Generation uint64 `json:"generation"`
	Payload    struct {
		Stage       string                  `json:"stage"`
		Drift       string                  `json:"drift"`
		Rows        []work50HostRow         `json:"rows"`
		Groups      []work50HostGroup       `json:"groups"`
		Diagnostics []startupHostDiagnostic `json:"diagnostics"`
	} `json:"payload"`
}

func readWork50HostStages(t *testing.T, app *App) []work50HostEvent {
	t.Helper()
	server := httptest.NewServer(app.handler())
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/events", nil)
	if err != nil {
		t.Fatal("create authenticated mixed-pin event request")
	}
	request.Header.Set("X-Agent-Marketplace-Token", app.Bootstrap().Credential)
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal("open authenticated mixed-pin event stream")
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatal("mixed-pin event stream returned unexpected status")
	}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	stages := make([]work50HostEvent, 0, 4)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var event work50HostEvent
		if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &event); err != nil {
			t.Fatal("decode mixed-pin host snapshot event")
		}
		if event.Type != "snapshot" {
			continue
		}
		stages = append(stages, event)
		if event.Payload.Stage == "final" {
			return stages
		}
	}
	if scanner.Err() != nil {
		t.Fatal("read mixed-pin host snapshot stream")
	}
	t.Fatal("mixed-pin host stream ended before final")
	return nil
}

func work50HostRun(t *testing.T, required bool, orgConfig func(fixture *startupfixture.Fixture) []byte, userConfig func(fixture *startupfixture.Fixture, source string) string, body func(app *App) []work50HostEvent) []work50HostEvent {
	t.Helper()
	var fixture *startupfixture.Fixture
	paths := startupHostFixture(t, func(source string) string {
		fixture = startupfixture.New(t, marketplace.DefaultCache())
		return userConfig(fixture, source)
	})
	orgDir := t.TempDir()
	orgPath := filepath.Join(orgDir, "config.yaml")
	if err := os.WriteFile(orgPath, orgConfig(fixture), 0o600); err != nil {
		t.Fatal("write owned mixed-pin organization config")
	}
	config.SetTestOrganizationConfigPath(t, orgPath)
	orgLockPath := config.Organization.LockPath(orgPath)
	if err := os.WriteFile(orgLockPath, fixture.OrganizationLock(t), 0o600); err != nil {
		t.Fatal("write owned mixed-pin organization lock")
	}
	paths = append(paths, orgDir, orgPath, orgLockPath)
	before := captureProtectedHostPaths(t, paths)
	app, err := NewApp(context.Background(), session.DependencyLifecycle{})
	if err != nil {
		t.Fatal("create host GUI for mixed organization pins")
	}
	t.Cleanup(app.close)
	stages := body(app)
	app.close()
	fixture.Server.Close()
	assertProtectedHostPathsUnchanged(t, paths, before)
	return stages
}

type work50HostIdentity struct {
	ID, Name, Kind, Registry, Scope, Group string
	Required, HarnessOverride              bool
	Harnesses                              string
}

func work50HostIdentities(rows []work50HostRow) []work50HostIdentity {
	identities := make([]work50HostIdentity, len(rows))
	for i, row := range rows {
		harnesses := ""
		if row.HarnessOverride {
			harnesses = strings.Join(row.Harnesses, "\x00")
		}
		identities[i] = work50HostIdentity{row.ID, row.Name, row.Kind, row.Registry, row.Scope, row.Group, row.Required, row.HarnessOverride, harnesses}
	}
	return identities
}

func work50HostGroupedLayout(rows []work50HostRow, groups []work50HostGroup) [][]work50HostIdentity {
	layout := make([][]work50HostIdentity, len(groups))
	for i, group := range groups {
		var members []work50HostRow
		for _, row := range rows {
			if row.Group == group.ID {
				members = append(members, row)
			}
		}
		slices.SortFunc(members, func(a, b work50HostRow) int {
			return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Kind, b.Kind), strings.Compare(a.Registry, b.Registry), strings.Compare(a.Scope, b.Scope), strings.Compare(a.ID, b.ID))
		})
		layout[i] = work50HostIdentities(members)
	}
	return layout
}
