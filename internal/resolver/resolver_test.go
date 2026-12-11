package resolver

import (
	"context"
	"errors"
	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"strings"
	"testing"
)

func ks(v ...string) config.KindSelector {
	if len(v) == 0 {
		return config.KindSelector{}
	}
	return config.KindSelector{Include: v}
}

func kse(include, exclude []string) config.KindSelector {
	return config.KindSelector{Include: include, Exclude: exclude}
}

// setCatalogKeys sets CatalogKey on each registry entry, matching the
// production behavior where catalog loading populates this field.
func setCatalogKeys(cfg *config.Config) {
	for i := range cfg.Registries {
		entry := &cfg.Registries[i]
		if entry.IsLocal() {
			path, _ := entry.ResolveLocalPath("")
			entry.CatalogKey = entry.BundlePath(path)
		} else {
			entry.CatalogKey = cache.CatalogKeyForEntry(entry.URL, entry.Ref, entry.Path)
		}
	}
}

func ck(url, ref string, extraPath ...string) string {
	p := ""
	if len(extraPath) > 0 {
		p = extraPath[0]
	}
	return cache.CatalogKeyForEntry(url, ref, p)
}

// spec: resource-prerequisites/registry-hint-credentials-are-redacted
func TestUserFacingWarningsRedactURLCredentials(t *testing.T) {
	const secretURL = "https://YOUR_USER_HERE:YOUR_TOKEN_HERE@example.com/registry.git"
	warnings := []struct {
		name string
		text string
	}{
		{
			name: "requirement remediation",
			text: (&UnmetRequirementWarning{
				ResourceKind: ir.KindSkill,
				ResourceName: "smoke-test-kb",
				Requirement:  catalog.Requirement{Kind: ir.KindMcpServer, Name: "genai-atlassian", Registry: secretURL},
			}).Remediation(),
		},
		{
			name: "collision error",
			text: (&NameCollisionError{Kind: ir.KindSkill, Name: "shared", Sources: []string{secretURL}}).Error(),
		},
		{
			name: "collision remediation",
			text: (&NameCollisionError{Kind: ir.KindSkill, Name: "shared", Sources: []string{secretURL}}).Remediation(),
		},
		{
			name: "collision warning",
			text: (&NameCollisionWarning{Kind: ir.KindSkill, Name: "shared", Winner: secretURL, RunnersUp: []string{secretURL}}).Error(),
		},
		{
			name: "selected not found",
			text: (&SelectedNotFoundError{Kind: ir.KindSkill, Name: "missing", URL: secretURL, Ref: "main"}).Error(),
		},
	}

	for _, tt := range warnings {
		t.Run(tt.name, func(t *testing.T) {
			if strings.Contains(tt.text, "YOUR_TOKEN_HERE") {
				t.Fatalf("warning leaked credentials: %s", tt.text)
			}
			if !strings.Contains(tt.text, "https://***@example.com/registry.git") {
				t.Fatalf("warning did not preserve redacted URL: %s", tt.text)
			}
		})
	}
}

// spec: resource-prerequisites/prerequisite-supplied-by-another-registry
func TestResolvePrerequisiteSatisfiedByAnotherRegistry(t *testing.T) {
	cfg := &config.Config{Registries: []config.RegistryEntry{
		{
			URL:    "git@example.com:skills.git",
			Ref:    "main",
			Skills: ks("smoke-test-kb"),
		},
		{
			URL: "git@example.com:other.git",
			Ref: "main",
			MCP: ks("genai-atlassian"),
		},
	}}
	setCatalogKeys(cfg)
	catalogs := map[string][]catalog.Entry{
		ck("git@example.com:skills.git", "main"): {
			{
				Kind: ir.KindSkill,
				Name: "smoke-test-kb",
				Resource: ir.NewSkill(
					"smoke-test-kb",
					"Smoke test knowledge",
					"",
					nil,
					map[string]any{
						"metadata": map[string]any{
							"requires": []any{
								map[string]any{
									"kind":     "mcp",
									"name":     "genai-atlassian",
									"registry": "git@example.com:hinted.git",
									"path":     "servers",
								},
							},
						},
					},
					ir.SourceRef{},
				),
			},
		},
		ck("git@example.com:other.git", "main"): {
			{Kind: ir.KindMcpServer, Name: "genai-atlassian"},
		},
	}

	resolved, errs := Resolve(cfg, catalogs, nil)
	if len(errs) != 0 {
		t.Fatalf("Resolve() errors = %v, want none; registry hint must not restrict satisfaction", errs)
	}
	if len(resolved) != 2 {
		t.Fatalf("Resolve() returned %d resources, want 2", len(resolved))
	}
}

// spec: resource-prerequisites/same-name-with-another-kind
func TestResolvePrerequisiteSameNameWithAnotherKind(t *testing.T) {
	cfg := &config.Config{Registries: []config.RegistryEntry{{
		URL:    "git@example.com:skills.git",
		Ref:    "main",
		Skills: ks("docs", "smoke-test-kb"),
	}}}
	setCatalogKeys(cfg)
	catalogs := map[string][]catalog.Entry{
		ck("git@example.com:skills.git", "main"): {
			{Kind: ir.KindSkill, Name: "docs"},
			{Kind: ir.KindSkill, Name: "smoke-test-kb", Resource: requirementTestSkillNamed("smoke-test-kb", "docs")},
		},
	}

	resolved, errs := Resolve(cfg, catalogs, nil)
	if len(resolved) != 2 {
		t.Fatalf("Resolve() returned %d resources, want 2", len(resolved))
	}
	if len(errs) != 1 {
		t.Fatalf("Resolve() errors = %v, want 1 unmet requirement warning", errs)
	}
	if !IsWarning(errs[0]) || !IsUnmetRequirement(errs[0]) {
		t.Fatalf("Resolve() error = %v, want unmet requirement warning", errs[0])
	}
	want := `skill "smoke-test-kb" requires mcp "docs", but it is not selected`
	if got := errs[0].Error(); got != want {
		t.Fatalf("warning Error() = %q, want %q", got, want)
	}
}

func requirementTestSkillNamed(name, requirement string) ir.Resource {
	return ir.NewSkill(
		name,
		"Smoke test knowledge",
		"",
		nil,
		map[string]any{
			"metadata": map[string]any{
				"requires": []any{"mcp:" + requirement},
			},
		},
		ir.SourceRef{},
	)
}

// spec: resource-selection/repository-winner-does-not-displace-a-user-scope-selection
// spec: resource-selection/same-scope-collision-keeps-one-winner
func TestResolveDifferentRegistriesCollideOnlyWithinInstallScope(t *testing.T) {
	tests := []struct {
		name    string
		sources []config.RegistryEntry
		want    []string
		warning bool
	}{
		{
			name: "different scopes are complementary",
			sources: []config.RegistryEntry{
				{URL: "git@example.com:user.git", Ref: "main", Source: config.UserPersonal, Skills: ks("shared")},
				{URL: "git@example.com:repo.git", Ref: "main", Source: config.RepoCommitted, Skills: ks("shared")},
			},
			want: []string{"git@example.com:user.git", "git@example.com:repo.git"},
		},
		{
			name: "machine collision does not include repository",
			sources: []config.RegistryEntry{
				{URL: "git@example.com:user.git", Ref: "main", Source: config.UserPersonal, Skills: ks("shared")},
				{URL: "git@example.com:required.git", Ref: "main", Source: config.Organization, Skills: ks("shared")},
				{URL: "git@example.com:repo.git", Ref: "main", Source: config.RepoCommitted, Skills: ks("shared")},
			},
			want:    []string{"git@example.com:user.git", "git@example.com:repo.git"},
			warning: true,
		},
		{
			name: "same scope still collides",
			sources: []config.RegistryEntry{
				{URL: "git@example.com:user.git", Ref: "main", Source: config.UserPersonal, Skills: ks("shared")},
				{URL: "git@example.com:required.git", Ref: "main", Source: config.Organization, Required: true, Skills: ks("shared")},
			},
			want:    []string{"git@example.com:required.git"},
			warning: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{Registries: tt.sources}
			setCatalogKeys(cfg)
			catalogs := make(map[string][]catalog.Entry)
			for _, source := range cfg.Registries {
				catalogs[source.CatalogKey] = []catalog.Entry{{Kind: ir.KindSkill, Name: "shared", Path: "/cache/" + source.URL}}
			}
			got, errs := Resolve(cfg, catalogs, nil)
			if len(got) != len(tt.want) {
				t.Fatalf("resolved %d artifacts, want %d: %#v", len(got), len(tt.want), got)
			}
			for i, want := range tt.want {
				if got[i].RegistryURL != want {
					t.Errorf("artifact %d registry = %q, want %q", i, got[i].RegistryURL, want)
				}
			}
			if !tt.warning {
				if len(errs) != 0 {
					t.Fatalf("cross-scope pair must not warn: %v", errs)
				}
				return
			}
			if len(errs) != 1 {
				t.Fatalf("expected one within-scope collision warning, got %v", errs)
			}
			var warning *NameCollisionWarning
			if !errors.As(errs[0], &warning) {
				t.Fatalf("expected name collision warning, got %T", errs[0])
			}
			wantWinner := "git@example.com:required.git"
			if tt.name == "machine collision does not include repository" {
				wantWinner = "git@example.com:user.git"
			}
			if warning.WinnerURL != wantWinner || len(warning.RunnersUp) != 1 || strings.Contains(errs[0].Error(), "repo.git") {
				t.Fatalf("warning must describe only machine participants: %+v", warning)
			}
		})
	}
}

type staticMarketplaceResolver struct {
	artifacts []ResolvedArtifact
}

func (r staticMarketplaceResolver) Resolve(context.Context, *config.Config, []hcc.Target, MarketplaceResolveMode) ([]ResolvedArtifact, []error) {
	return r.artifacts, nil
}

// resolvedNames returns a set of resource names from a resolved artifact list.
func resolvedNames(got []ResolvedArtifact) map[string]bool {
	names := make(map[string]bool)
	for _, r := range got {
		names[r.Name] = true
	}
	return names
}
