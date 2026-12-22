package e2e_test

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	mpconfig "github.com/Adyen/agent-marketplace/pkg/marketplace/config"
)

const hostedFactoryPackage = "teams/development/plugins/golden-path/"

func hostedFactoryFixture() RegistryDef {
	return RegistryDef{Files: map[string]string{
		"teams/.factory-plugin/marketplace.json":                `{"name":"team","plugins":[{"name":"golden-path","source":"./development/plugins/golden-path"}]}`,
		hostedFactoryPackage + ".factory-plugin/plugin.json":    `{"name":"golden-path","version":"1.0.0","description":"Team workflow","license":"MIT"}`,
		hostedFactoryPackage + "skills/package-member/SKILL.md": "---\nname: package-member\ndescription: Member one\n---\nFirst package revision\n",
		"skills/golden-path/SKILL.md":                           "---\nname: golden-path\ndescription: Independent selection\nlicense: MIT\n---\nIndependent skill\n",
	}}
}

// spec: marketplace-publication/independent-skill-wins-in-either-root-order
func TestHostedFactoryStandalonePrecedence(t *testing.T) {
	fixture := hostedFactoryFixture()
	const header = "---\nname: review\ndescription: Review\nlicense: MIT\n---\n"
	fixture.Files["standalone/skills/review/SKILL.md"] = header + "Independent review\n"
	teams := mpconfig.RegistryRoot{Path: "teams", SourceHarness: "factory"}
	standalone := mpconfig.RegistryRoot{Path: "standalone", SourceHarness: "factory"}
	for _, roots := range [][]mpconfig.RegistryRoot{{teams, standalone}, {standalone, teams}} {
		t.Run(roots[0].Path+" first", func(t *testing.T) {
			env := newEnv(t)
			env.InitGitRepo()
			git := newGitHTTPServer(t, env.repos)
			t.Cleanup(git.Close)
			target := newMarketplaceTarget(t, env, "sample", fixture, git.URL, "hub", "sample", t.TempDir())
			pushRegistryFiles(t, target.bareURL, map[string]string{
				hostedFactoryPackage + "skills/review/SKILL.md": header + "Packaged review\n",
			})
			target.cfg.Registries[0].Roots = roots
			target.reindex(t, target.cfg)
			env.WriteGlobalConfig(v4("harnesses: [factory]"))
			env.WriteRepoConfig(v4(
				"sources: {marketplace: {marketplace: '"+target.server.URL+"'}}",
				"resources: {marketplace: {include: [sample/skill/review, sample/plugin/golden-path]}}",
			))
			if result := env.RunAM("sync"); result.ExitCode != 0 {
				t.Fatal(result.Combined)
			}
			env.AssertFileContains("/workspace/.factory/skills/golden-path-review/SKILL.md", "Packaged review")
			env.AssertFileContains("/workspace/.factory/skills/review/SKILL.md", "Independent review")
		})
	}
}

func assertHostedPluginCompatibility(t *testing.T, base string) {
	t.Helper()
	type capabilities struct {
		ResourceKinds    []string `json:"resource_kinds"`
		AcquisitionModes []string `json:"acquisition_modes"`
	}
	for _, tc := range []struct {
		name  string
		optIn bool
		kinds []string
		pages []string
	}{
		{"released", false, []string{"skill", "command", "subagent", "hook", "mcpserver", "collection"}, []string{"skill", ""}},
		{"plugin-aware", true, []string{"skill", "command", "subagent", "hook", "mcpserver", "collection", "plugin"}, []string{"plugin", "skill"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var discovery, direct capabilities
			readHostedPluginResponse(t, base+"/.well-known/agent-marketplace.json", tc.optIn, &discovery)
			readHostedPluginResponse(t, base+"/api/v1/capabilities", tc.optIn, &direct)
			for _, got := range []capabilities{discovery, direct} {
				if !slices.Equal(got.ResourceKinds, tc.kinds) || !slices.Equal(got.AcquisitionModes, []string{"index-only", "mirror"}) {
					t.Errorf("capabilities = %+v, want kinds %v and both acquisition modes", got, tc.kinds)
				}
			}
			for offset, kind := range tc.pages {
				path := []string{"/api/v1/search?q=golden-path&limit=1", "/api/v1/search?q=golden-path&limit=1&offset=1"}[offset]
				var page struct {
					Items []struct {
						Kind string `json:"kind"`
						Name string `json:"name"`
					} `json:"items"`
					Total int `json:"total"`
				}
				readHostedPluginResponse(t, base+path, tc.optIn, &page)
				wantTotal := 1
				if tc.optIn {
					wantTotal = 2
				}
				if page.Total != wantTotal {
					t.Errorf("offset %d: total = %d, want %d", offset, page.Total, wantTotal)
				}
				if kind == "" {
					if len(page.Items) != 0 {
						t.Errorf("offset %d: expected no results, got %+v", offset, page.Items)
					}
				} else if len(page.Items) != 1 || page.Items[0].Kind != kind || page.Items[0].Name != "golden-path" {
					t.Errorf("offset %d: want %s/golden-path, got %+v", offset, kind, page.Items)
				}
			}
		})
	}
}

func readHostedPluginResponse(t *testing.T, url string, optIn bool, dst any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if optIn {
		req.Header.Set("X-Agent-Marketplace-Plugins", "1")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d: %s", url, res.StatusCode, body)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	if !slices.Contains(res.Header.Values("Vary"), "X-Agent-Marketplace-Plugins") {
		t.Errorf("GET %s: Vary = %v, want X-Agent-Marketplace-Plugins", url, res.Header.Values("Vary"))
	}
}

// spec: marketplace-api/same-name-across-kinds
// spec: marketplace-api/released-v5-clients-retain-hosted-access
// spec: plugin-packages/rejected-plugin-revision
func TestHostedFactoryPluginAPIAndRefusals(t *testing.T) {
	env := newEnv(t)
	env.InitGitRepo()
	git := newGitHTTPServer(t, env.repos)
	t.Cleanup(git.Close)
	target := newMarketplaceTarget(t, env, "awesome-ai", hostedFactoryFixture(), git.URL, "hub", "awesome-ai", filepath.Join(env.workspace, "server"))
	base := target.server.URL
	env.WriteGlobalConfig(v4("harnesses: [factory]"))
	env.WriteRepoConfig(v4(
		"sources: {marketplace: {marketplace: '"+base+"'}}",
		"resources: {marketplace: {include: [awesome-ai/skill/golden-path]}}",
	))
	initial := env.RunAM("sync")
	if initial.ExitCode != 0 {
		t.Fatalf("sync independent skill: %s", initial.Combined)
	}

	t.Run("compatibility", func(t *testing.T) { assertHostedPluginCompatibility(t, base) })
	for query, want := range map[string][]string{"": {"plugin", "skill"}, "&kind=plugin": {"plugin"}} {
		var response struct {
			Items []struct {
				Kind string `json:"kind"`
				Name string `json:"name"`
			} `json:"items"`
		}
		readHostedPluginResponse(t, base+"/api/v1/search?q=golden-path"+query, true, &response)
		var kinds []string
		for _, item := range response.Items {
			if item.Name != "golden-path" {
				t.Errorf("unexpected search result: %+v", item)
			}
			kinds = append(kinds, item.Kind)
		}
		slices.Sort(kinds)
		if !slices.Equal(kinds, want) {
			t.Errorf("search %q returned kinds %v, want %v", query, kinds, want)
		}
	}
	if t.Failed() {
		return
	}

	type detail struct {
		Digest string `json:"content_digest"`
		Plugin struct {
			Version string `json:"version"`
			Members []struct {
				Kind string `json:"kind"`
				Name string `json:"name"`
			} `json:"members"`
		} `json:"plugin"`
	}
	readDetail := func(suffix string) detail {
		t.Helper()
		var d detail
		if err := json.Unmarshal([]byte(getPublicGate(t, base+"/api/v1/resources/awesome-ai/plugin/golden-path"+suffix)), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	check := func(d detail, version string, members ...string) {
		t.Helper()
		var got []string
		for _, member := range d.Plugin.Members {
			got = append(got, member.Kind+"/"+member.Name)
		}
		slices.Sort(got)
		if !strings.HasPrefix(d.Digest, "sha256:") || d.Plugin.Version != version || !slices.Equal(got, members) {
			t.Fatalf("got revision %q, version %q, members %v; want version %q, members %v", d.Digest, d.Plugin.Version, got, version, members)
		}
	}
	first := readDetail("")
	check(first, "1.0.0", "skill/package-member")
	pushRegistryFiles(t, target.bareURL, map[string]string{
		hostedFactoryPackage + ".factory-plugin/plugin.json": `{"name":"golden-path","version":"2.0.0","description":"Team workflow","license":"MIT"}`,
		hostedFactoryPackage + "skills/second/SKILL.md":      "---\nname: second\ndescription: Added member\n---\nNew member\n",
		hostedFactoryPackage + "resources/disallowed.txt":    "Invalid UTF-8 support: \xff\xe2",
	})
	target.reindex(t, target.cfg)
	latest := readDetail("")
	check(latest, "2.0.0", "skill/package-member", "skill/second")
	check(readDetail("/revisions/"+first.Digest), "1.0.0", "skill/package-member")

	const locator = "marketplace:awesome-ai/plugin/golden-path@"
	env.AssertFileContains("/workspace/.factory/skills/golden-path/SKILL.md", "Independent skill")
	fingerprint := func(path string) string {
		t.Helper()
		value, err := pathFingerprint(filepath.Join(env.workspace, path))
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	refuse := func(digest, diagnostic string) {
		t.Helper()
		configBefore, harnessBefore := fingerprint(".agents"), fingerprint(".factory")
		result := env.RunAM("install", "--scope", "repo", locator+digest, "--yes")
		if result.ExitCode == 0 || !strings.Contains(strings.ToLower(result.Combined), diagnostic) {
			t.Fatalf("install = %d, want %s refusal:\n%s", result.ExitCode, diagnostic, result.Combined)
		}
		if fingerprint(".agents") != configBefore || fingerprint(".factory") != harnessBefore {
			t.Fatal("refusal modified authored configuration, lock, or independent output")
		}
	}
	refuse(latest.Digest, "assessment rejected revision")

	var independent struct {
		ArchiveDigest string `json:"archive_digest"`
	}
	if err := json.Unmarshal([]byte(getPublicGate(t, base+"/api/v1/resources/awesome-ai/skill/golden-path")), &independent); err != nil {
		t.Fatal(err)
	}
	wrongArchive := []byte(getPublicGate(t, base+"/api/v1/archives/sha256/"+strings.TrimPrefix(independent.ArchiveDigest, "sha256:")))
	var corruptReads atomic.Int32
	handler := target.handler
	target.setHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/archives/") || strings.HasPrefix(r.URL.Path, "/api/v1/artifacts/") {
			corruptReads.Add(1)
			_, _ = w.Write(wrongArchive)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	refuse(first.Digest, "digest")
	if corruptReads.Load() == 0 {
		t.Fatal("integrity refusal did not fetch the corrupted archive")
	}
	target.revoke(t, MarketplaceRevocations{Revisions: []string{"hub/awesome-ai-id/plugin/golden-path@" + first.Digest}})
	refuse(first.Digest, "revoked")
}
