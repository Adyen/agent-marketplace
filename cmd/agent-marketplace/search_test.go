package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

func searchCommandServer(t *testing.T, fail bool) *httptest.Server {
	return searchCommandServerWithInstance(t, "mp-public", fail)
}

func searchCommandServerWithInstance(t *testing.T, instanceID string, fail bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/agent-marketplace.json" {
			_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown(instanceID, "https://example.com"))
			return
		}
		if r.URL.Path != "/api/v1/search" {
			http.NotFound(w, r)
			return
		}
		if fail {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"down"}`))
			return
		}
		resp := marketplaceSearchResponse{
			Items: []mpapi.ResourceListItem{
				{RegistryID: "src", RegistrySlug: "src", Kind: "skill", Name: "review", Revision: "sha256:" + strings.Repeat("a", 64), ContentDigest: "sha256:" + strings.Repeat("a", 64), Score: 1.0, Description: "Review skill"},
			},
			Total: 1, Offset: 0, Limit: 100,
		}
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		_ = enc.Encode(resp)
	}))
}

type marketplaceSearchResponse struct {
	Items  []mpapi.ResourceListItem `json:"items"`
	Total  int                      `json:"total"`
	Offset int                      `json:"offset"`
	Limit  int                      `json:"limit"`
}

func TestSearchCommandJSONOutput(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	repoRoot := t.TempDir()
	withWorkingDir(t, repoRoot)

	server := searchCommandServer(t, false)
	defer server.Close()

	writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), fmt.Sprintf(`
apiVersion: agent-marketplace/v4
sources:
  public: {marketplace: %s}
`, server.URL))

	output, err := executeCommand("search", "--marketplace", "public", "--output", "json", "review")
	if err != nil {
		t.Fatalf("expected search to succeed: %v\n%s", err, output)
	}
	if !strings.Contains(output, `"name": "review"`) {
		t.Fatalf("expected review in output, got:\n%s", output)
	}
	if !strings.Contains(output, `"marketplace": "public"`) {
		t.Fatalf("expected marketplace annotation, got:\n%s", output)
	}
	if strings.Contains(output, `"score"`) {
		t.Fatalf("expected score to be omitted from JSON output, got:\n%s", output)
	}
}

func TestSearchCommandWithoutKindReturnsEveryResourceKind(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	repoRoot := t.TempDir()
	withWorkingDir(t, repoRoot)

	var receivedKind string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/agent-marketplace.json":
			_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("mp-public", "https://example.com"))
		case "/api/v1/search":
			receivedKind = r.URL.Query().Get("kind")
			items := []mpapi.ResourceListItem{
				{RegistryID: "src", RegistrySlug: "src", Kind: mpapi.KindMcpServer, Name: "genai-architect", Revision: "sha256:" + strings.Repeat("a", 64), ContentDigest: "sha256:" + strings.Repeat("a", 64), Score: 1},
				{RegistryID: "src", RegistrySlug: "src", Kind: mpapi.KindSkill, Name: "architecture", Revision: "sha256:" + strings.Repeat("b", 64), ContentDigest: "sha256:" + strings.Repeat("b", 64), Score: 0.5},
			}
			if receivedKind == "skill" {
				items = items[1:]
			}
			_ = json.NewEncoder(w).Encode(marketplaceSearchResponse{
				Items: items,
				Total: 2, Limit: 100,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), fmt.Sprintf(`
apiVersion: agent-marketplace/v4
sources:
  public: {marketplace: %s}
`, server.URL))

	output, err := executeCommand("search", "--output", "json", "architect")
	if err != nil {
		t.Fatalf("expected search to succeed: %v\n%s", err, output)
	}
	if receivedKind != "" {
		t.Fatalf("search sent implicit kind filter %q", receivedKind)
	}
	if !strings.Contains(output, `"name": "genai-architect"`) || !strings.Contains(output, `"name": "architecture"`) {
		t.Fatalf("expected MCP server and skill in output, got:\n%s", output)
	}
	if _, err := executeCommand("search", "--output", "json", "--kind", "mcp", "architect"); err != nil || receivedKind != "mcpserver" {
		t.Fatalf("MCP kind was not forwarded as mcpserver: kind=%q error=%v", receivedKind, err)
	}
	skillOutput, err := executeCommand("search", "--output", "json", "--kind", "skill", "architect")
	if err != nil || receivedKind != "skill" || !strings.Contains(skillOutput, "architecture") || strings.Contains(skillOutput, "genai-architect") {
		t.Fatalf("skill kind filter changed: kind=%q error=%v output=%s", receivedKind, err, skillOutput)
	}
}

// spec: target-profile-place/search-lists-adapters-and-scoped-resources
func TestSearchCommandFindsAdapterResources(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	repoRoot := t.TempDir()
	withWorkingDir(t, repoRoot)

	digestA := "sha256:" + strings.Repeat("a", 64)
	digestB := "sha256:" + strings.Repeat("b", 64)
	digestC := "sha256:" + strings.Repeat("c", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/agent-marketplace.json":
			_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("mp-public", "https://example.com"))
		case "/api/v1/search":
			items := []mpapi.ResourceListItem{
				{RegistryID: "src", RegistrySlug: "src", Kind: mpapi.KindSkill, Name: "review", Revision: digestA, ContentDigest: digestA, Score: 1.0},
			}
			if features := r.Header.Values("X-Agent-Marketplace-Features"); len(features) == 1 && features[0] == mpapi.TargetProfilePlaceFeature {
				items = append(items,
					mpapi.ResourceListItem{RegistryID: "src", RegistrySlug: "src", Kind: nameutil.TargetProfileKind, Name: "invented-app", Revision: digestB, ContentDigest: digestB, Score: 0.9},
					mpapi.ResourceListItem{RegistryID: "src", RegistrySlug: "src", Kind: "invented-app/mod", Name: "night-light", Revision: digestC, ContentDigest: digestC, Score: 0.8},
				)
			}
			_ = json.NewEncoder(w).Encode(marketplaceSearchResponse{
				Items: items,
				Total: len(items), Limit: 100,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), fmt.Sprintf(`
apiVersion: agent-marketplace/v4
sources:
  public: {marketplace: %s}
`, server.URL))

	output, err := executeCommand("search", "--marketplace", "public", "night")
	if err != nil {
		t.Fatalf("expected search to succeed: %v\n%s", err, output)
	}
	for _, want := range []string{"review", "adapter", "invented-app", "invented-app.mod", "night-light"} {
		if !strings.Contains(output, want) {
			t.Errorf("search output missing %q:\n%s", want, output)
		}
	}
}

func TestSearchCommandLimitOffsetBounds(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	withWorkingDir(t, t.TempDir())
	server := searchCommandServer(t, false)
	defer server.Close()
	writeConfig(t, filepath.Join(home, ".agents", "config.yaml"), fmt.Sprintf("apiVersion: agent-marketplace/v4\nsources:\n  public: {marketplace: %s}\n", server.URL))
	positive, err := executeCommand("search", "--marketplace", "public", "--output", "json", "--limit", "1")
	if err != nil || !strings.Contains(positive, `"name": "review"`) {
		t.Fatalf("limited search failed to return the fixture: %q, %v", positive, err)
	}
	paged, err := executeCommand("search", "--marketplace", "public", "--output", "json", "--limit", "1", "--offset", "1")
	var result struct {
		Results []struct {
			Name string `json:"name"`
		} `json:"results"`
	}
	if parseErr := json.Unmarshal([]byte(paged), &result); err != nil || parseErr != nil || len(result.Results) != 0 {
		t.Fatalf("offset did not skip the only result: %q, err=%v, parse=%v", paged, err, parseErr)
	}
	for _, args := range [][]string{{"search", "--limit", "-1"}, {"search", "--offset", "-1"}} {
		if output, err := executeCommand(args...); err == nil {
			t.Fatalf("invalid bound %v succeeded: %s", args, output)
		}
	}
}
