package localapi

import (
	"bufio"
	"context"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/session"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newUserAPIFixture(t *testing.T, writeRoot bool) (home, repo string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	config.SetTestOrganizationConfigPath(t, filepath.Join(t.TempDir(), "missing-org.yaml"))

	source := t.TempDir()
	writeFile(t, filepath.Join(source, "solo", "SKILL.md"), fixtureSkillBody)
	if writeRoot {
		writeFile(t, filepath.Join(home, ".agents", "config.yaml"),
			"apiVersion: agent-marketplace/v4\nharnesses: [devin]\nsources:\n  local: {directory: "+source+"}\nresources:\n  local: {all: true}\n")
	}

	repo = t.TempDir()
	writeFile(t, filepath.Join(repo, ".agents", "config.yaml"), "apiVersion: [broken\n")
	writeFile(t, filepath.Join(repo, ".agents", "config.local.yaml"), "registries: [broken\n")
	t.Chdir(repo)
	return home, repo
}

func newUserAPI(t *testing.T, lifecycle session.DependencyLifecycle) (*API, string, string) {
	t.Helper()
	home, repo := newUserAPIFixture(t, true)
	api, err := NewUser(context.Background(), home, lifecycle, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.Close)
	return api, home, repo
}

func streamEvents(t *testing.T, api *API) <-chan sessionEvent {
	t.Helper()
	server := httptest.NewServer(api.Handler())
	t.Cleanup(server.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Agent-Marketplace-Token", api.Credential())
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })

	events := make(chan sessionEvent, 64)
	go func() {
		defer close(events)
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 1<<20), 1<<20)
		var raw strings.Builder
		for scanner.Scan() {
			line := scanner.Text()
			if line != "" {
				if strings.HasPrefix(line, "data:") {
					raw.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
				}
				continue
			}
			payload := raw.String()
			raw.Reset()
			if payload == "" {
				continue
			}
			var event sessionEvent
			if err := json.Unmarshal([]byte(payload), &event); err != nil {
				continue
			}
			events <- event
		}
	}()
	return events
}

func nextEvent(t *testing.T, events <-chan sessionEvent) sessionEvent {
	t.Helper()
	select {
	case event, ok := <-events:
		if !ok {
			t.Fatal("event stream closed")
		}
		return event
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting for event")
		return sessionEvent{}
	}
}

func (e sessionEvent) snapshotStage() string {
	data, err := json.Marshal(e.Payload)
	if err != nil {
		return ""
	}
	var snapshot snapshotDTO
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ""
	}
	return snapshot.Stage
}
