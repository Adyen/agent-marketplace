package resolver

import (
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/plugindecode"
	"strings"
	"testing"
)

func pluginMembers(pairs ...[2]string) []ir.PluginMember {
	var out []ir.PluginMember
	for _, pair := range pairs {
		var resource ir.Resource
		switch pair[0] {
		case "skill":
			resource = ir.NewSkill(pair[1], "", "", nil, nil, ir.SourceRef{})
		case "command":
			resource = ir.NewCommand(pair[1], "", "", nil, ir.SourceRef{})
		default:
			resource = ir.NewSkill(pair[1], "", "", nil, nil, ir.SourceRef{})
		}
		out = append(out, ir.PluginMember{Resource: resource})
	}
	return out
}

func pluginCatalogEntry(name, format string, members []ir.PluginMember, refusal *diag.Diagnostic, source plugindecode.CatalogSource) catalog.Entry {
	return catalog.Entry{
		Kind: ir.KindPlugin,
		Name: name,
		Plugin: &catalog.PluginEntry{
			Format:  format,
			Source:  source,
			Members: members,
			Refusal: refusal,
		},
	}
}

func pluginDecisions(pairs ...[2]string) []config.V4SelectionDecision {
	var out []config.V4SelectionDecision
	for _, pair := range pairs {
		out = append(out, config.V4SelectionDecision{
			Action:  config.V4SelectionExplicit,
			Locator: pair[0] + "/" + pair[1],
			Request: &config.V4ResourceRequest{Kind: pair[0], Name: pair[1]},
		})
	}
	return out
}

func pluginRequestDecision(name string, opts config.V4ResourceOptions) config.V4SelectionDecision {
	return config.V4SelectionDecision{
		Action:  config.V4SelectionExplicit,
		Locator: "plugin/" + name,
		Request: &config.V4ResourceRequest{Kind: "plugin", Name: name, Options: opts},
	}
}

func formatEntry(format string, decisions []config.V4SelectionDecision) config.RegistryEntry {
	return config.RegistryEntry{
		URL:         "git@example.com:kit.git",
		Ref:         "main",
		V4Kind:      config.V4SourceGit,
		Format:      format,
		V4Decisions: decisions,
	}
}

func pluginArtifacts(resolved []ResolvedArtifact) []ResolvedArtifact {
	var out []ResolvedArtifact
	for _, a := range resolved {
		if a.Kind == ir.KindPlugin {
			out = append(out, a)
		}
	}
	return out
}

func errStrings(errs []error) string {
	var b strings.Builder
	for _, e := range errs {
		b.WriteString(e.Error())
		b.WriteString("\n")
	}
	return b.String()
}

// spec: plugin-packages/direct-selection-of-a-plugin-member-is-refused
func TestResolveRefusesDirectPluginMemberSelection(t *testing.T) {
	entry := formatEntry("claude-marketplace", pluginDecisions([2]string{"skill", "review"}))
	cfg := &config.Config{Registries: []config.RegistryEntry{entry}}
	setCatalogKeys(cfg)
	catalogs := map[string][]catalog.Entry{cfg.Registries[0].CatalogKey: {
		pluginCatalogEntry("review-kit", "claude-plugin",
			pluginMembers([2]string{"skill", "review"}), nil, plugindecode.CatalogSource{Kind: "path", Path: "plugins/review-kit"}),
	}}

	_, errs := Resolve(cfg, catalogs, nil)
	text := errStrings(errs)
	if !strings.Contains(text, "plugin.member-direct-selection") || !strings.Contains(text, "plugin/review-kit") {
		t.Fatalf("expected plugin.member-direct-selection naming plugin/review-kit, got: %v", errs)
	}
}

// spec: plugin-packages/exclusion-of-an-unknown-member-is-refused
func TestResolveRefusesUnknownMemberExclusion(t *testing.T) {
	decision := pluginRequestDecision("review-kit", config.V4ResourceOptions{Exclude: []string{"command/nope"}})
	entry := formatEntry("claude-marketplace", []config.V4SelectionDecision{decision})
	cfg := &config.Config{Registries: []config.RegistryEntry{entry}}
	setCatalogKeys(cfg)
	catalogs := map[string][]catalog.Entry{cfg.Registries[0].CatalogKey: {
		pluginCatalogEntry("review-kit", "claude-plugin",
			pluginMembers([2]string{"skill", "review"}), nil, plugindecode.CatalogSource{Kind: "path", Path: "plugins/review-kit"}),
	}}

	_, errs := Resolve(cfg, catalogs, nil)
	text := errStrings(errs)
	if !strings.Contains(text, "plugin.member.unknown-exclusion") || !strings.Contains(text, "command/nope") {
		t.Fatalf("expected plugin.member.unknown-exclusion naming command/nope, got: %v", errs)
	}
}

// spec: plugin-packages/same-named-members-of-two-plugins-stay-distinct
func TestResolveSameNamedMembersStayDistinct(t *testing.T) {
	entry := formatEntry("claude-marketplace", pluginDecisions([2]string{"plugin", "review-kit"}, [2]string{"plugin", "lint-kit"}))
	cfg := &config.Config{Registries: []config.RegistryEntry{entry}}
	setCatalogKeys(cfg)
	catalogs := map[string][]catalog.Entry{cfg.Registries[0].CatalogKey: {
		pluginCatalogEntry("review-kit", "claude-plugin",
			pluginMembers([2]string{"skill", "review"}), nil, plugindecode.CatalogSource{Kind: "path", Path: "plugins/review-kit"}),
		pluginCatalogEntry("lint-kit", "claude-plugin",
			pluginMembers([2]string{"skill", "review"}), nil, plugindecode.CatalogSource{Kind: "path", Path: "plugins/lint-kit"}),
	}}

	resolved, errs := Resolve(cfg, catalogs, nil)
	if len(errs) != 0 {
		t.Fatalf("resolve errors: %v", errs)
	}
	plugins := pluginArtifacts(resolved)
	if len(plugins) != 2 {
		t.Fatalf("expected two plugin artifacts, got %#v", resolved)
	}
	for _, p := range plugins {
		if p.Selection == nil || len(p.Selection.Members) != 1 || p.Selection.Members[0].Key() != "skill/review" {
			t.Fatalf("plugin %q lost its member: %#v", p.Name, p.Selection)
		}
	}
	if plugins[0].Name == plugins[1].Name {
		t.Fatalf("plugins collapsed: %#v", plugins)
	}
}

// spec: plugin-packages/matching-loose-resource-is-not-deduplicated-against-a-member
func TestResolveLooseResourceNotDeduplicatedAgainstMember(t *testing.T) {
	loose := config.RegistryEntry{URL: "git@example.com:loose.git", Ref: "main", Skills: ks("review")}
	entry := formatEntry("claude-marketplace", pluginDecisions([2]string{"plugin", "review-kit"}))
	cfg := &config.Config{Registries: []config.RegistryEntry{loose, entry}}
	setCatalogKeys(cfg)
	catalogs := map[string][]catalog.Entry{
		cfg.Registries[0].CatalogKey: {{Kind: ir.KindSkill, Name: "review"}},
		cfg.Registries[1].CatalogKey: {
			pluginCatalogEntry("review-kit", "claude-plugin",
				pluginMembers([2]string{"skill", "review"}), nil, plugindecode.CatalogSource{Kind: "path", Path: "plugins/review-kit"}),
		},
	}

	resolved, errs := Resolve(cfg, catalogs, nil)
	var looseSkill, plugin ResolvedArtifact
	for _, a := range resolved {
		if a.Kind == ir.KindSkill && a.Name == "review" {
			looseSkill = a
		}
		if a.Kind == ir.KindPlugin {
			plugin = a
		}
	}
	if looseSkill.Name == "" || plugin.Name == "" {
		t.Fatalf("loose skill and plugin member must both be planned, got %#v (errs=%v)", resolved, errs)
	}
}
