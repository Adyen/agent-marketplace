package resolver

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/skill"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
)

func requiringSkill(name string, requires ...any) ir.Resource {
	return ir.NewSkill(
		name,
		"Requires test knowledge",
		"",
		nil,
		map[string]any{"metadata": map[string]any{"requires": requires}},
		ir.SourceRef{},
	)
}

func requiresConfig(expand bool, skills ...string) *config.Config {
	cfg := &config.Config{
		Requires: &config.RequiresConfig{Expand: &expand},
		Registries: []config.RegistryEntry{{
			URL:    "git@example.com:skills.git",
			Ref:    "main",
			Skills: ks(skills...),
		}},
	}
	setCatalogKeys(cfg)
	return cfg
}

func requiresCatalogs(entries ...catalog.Entry) map[string][]catalog.Entry {
	return map[string][]catalog.Entry{ck("git@example.com:skills.git", "main"): entries}
}

// spec: resource-prerequisites/advisory-preview-is-idempotent
func TestResolveDisabledExpansionPreviewIdempotent(t *testing.T) {
	cfg := requiresConfig(false, "parent")
	catalogs := requiresCatalogs(
		catalog.Entry{Kind: ir.KindSkill, Name: "parent", Resource: requiringSkill("parent", "skill:sibling", "skill:sibling")},
		catalog.Entry{Kind: ir.KindSkill, Name: "sibling"},
	)

	var first, second []ResolvedArtifact
	resolvedFirst, _ := Resolve(cfg, catalogs, nil, WithImpliedPreview(&first))
	resolvedSecond, _ := Resolve(cfg, catalogs, nil, WithImpliedPreview(&second))

	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("preview must dedupe repeated declarations, got %#v and %#v", resolvedNames(first), resolvedNames(second))
	}
	if len(resolvedFirst) != len(resolvedSecond) {
		t.Fatalf("repeated resolution changed selections: %d vs %d", len(resolvedFirst), len(resolvedSecond))
	}
}

// spec: resource-prerequisites/existing-selection-satisfies-by-kind-and-name
func TestResolveEnabledExpansionSatisfiedByOtherRegistry(t *testing.T) {
	expand := true
	cfg := &config.Config{Requires: &config.RequiresConfig{Expand: &expand}, Registries: []config.RegistryEntry{
		{URL: "git@example.com:skills.git", Ref: "main", Skills: ks("parent")},
		{URL: "git@example.com:other.git", Ref: "main", Skills: ks("sibling")},
	}}
	setCatalogKeys(cfg)
	catalogs := map[string][]catalog.Entry{
		ck("git@example.com:skills.git", "main"): {
			{Kind: ir.KindSkill, Name: "parent", Resource: requiringSkill("parent", "skill:sibling")},
		},
		ck("git@example.com:other.git", "main"): {
			{Kind: ir.KindSkill, Name: "sibling"},
		},
	}

	resolved, errs := Resolve(cfg, catalogs, nil)
	if len(errs) != 0 {
		t.Fatalf("Resolve() errors = %v, want none", errs)
	}
	if len(resolved) != 2 {
		t.Fatalf("selection by kind+name from any source must satisfy, got %v", resolvedNames(resolved))
	}
}

// spec: resource-prerequisites/unconfigured-git-hint-has-no-fallback
// spec: resource-prerequisites/unconfigured-hint-has-source-not-configured-reason
func TestResolveEnabledExpansionUnconfiguredHintNoFallback(t *testing.T) {
	expand := true
	cfg := &config.Config{Requires: &config.RequiresConfig{Expand: &expand}, Registries: []config.RegistryEntry{
		{URL: "git@example.com:skills.git", Ref: "main", Skills: ks("parent")},
	}}
	setCatalogKeys(cfg)
	catalogs := requiresCatalogs(
		catalog.Entry{Kind: ir.KindSkill, Name: "parent", Resource: requiringSkill("parent",
			map[string]any{"kind": "skill", "name": "sibling", "registry": "git@example.com:unconfigured.git"})},
		catalog.Entry{Kind: ir.KindSkill, Name: "sibling"},
	)

	resolved, errs := Resolve(cfg, catalogs, nil)
	if resolvedNames(resolved)["sibling"] {
		t.Fatal("unconfigured hint must not fall back to the requiring source")
	}
	var unmet *UnmetRequirementWarning
	for _, err := range errs {
		if errors.As(err, &unmet) {
			break
		}
	}
	if unmet == nil {
		t.Fatalf("want unmet warning, got %v", errs)
		return
	}
	if unmet.Reason != UnmetReasonSourceNotConfigured {
		t.Fatalf("unmet reason = %q, want %q", unmet.Reason, UnmetReasonSourceNotConfigured)
	}
}

// spec: resource-prerequisites/excluded-prerequisite-is-required
func TestResolveEnabledExpansionRequiredEntrySuppliesExcluded(t *testing.T) {
	expand := true
	cfg := &config.Config{Requires: &config.RequiresConfig{Expand: &expand}, Registries: []config.RegistryEntry{
		{URL: "git@example.com:skills.git", Ref: "main", Skills: kse([]string{"parent"}, []string{"sibling"})},
		{URL: "git@example.com:required.git", Ref: "main", Required: true, Skills: ks("sibling")},
	}}
	setCatalogKeys(cfg)
	catalogs := map[string][]catalog.Entry{
		ck("git@example.com:skills.git", "main"): {
			{Kind: ir.KindSkill, Name: "parent", Resource: requiringSkill("parent", "skill:sibling")},
		},
		ck("git@example.com:required.git", "main"): {
			{Kind: ir.KindSkill, Name: "sibling"},
		},
	}

	resolved, errs := Resolve(cfg, catalogs, nil)
	if len(errs) != 0 {
		t.Fatalf("Resolve() errors = %v, want none; required entry must keep prerequisite selected", errs)
	}
	if !resolvedNames(resolved)["sibling"] {
		t.Fatal("required entry must supply the prerequisite")
	}
}

// spec: resource-prerequisites/cycles-and-competing-implied-candidates-resolve-deterministically
func TestResolveEnabledExpansionCyclesTerminate(t *testing.T) {
	cfg := requiresConfig(true, "alpha")
	catalogs := requiresCatalogs(
		catalog.Entry{Kind: ir.KindSkill, Name: "alpha", Resource: requiringSkill("alpha", "skill:beta")},
		catalog.Entry{Kind: ir.KindSkill, Name: "beta", Resource: requiringSkill("beta", "skill:alpha")},
	)

	resolved, errs := Resolve(cfg, catalogs, nil)
	if len(errs) != 0 {
		t.Fatalf("Resolve() errors = %v, want none", errs)
	}
	names := resolvedNames(resolved)
	if !names["alpha"] || !names["beta"] {
		t.Fatalf("cycle must resolve both members, got %v", names)
	}
}

// spec: resource-prerequisites/direct-selection-wins-an-implied-collision
func TestResolveEnabledExpansionDirectSelectionWins(t *testing.T) {
	expand := true
	cfg := &config.Config{Requires: &config.RequiresConfig{Expand: &expand}, Registries: []config.RegistryEntry{
		{URL: "git@example.com:skills.git", Ref: "main", Skills: ks("parent")},
		{URL: "git@example.com:direct.git", Ref: "main", Skills: ks("sibling")},
	}}
	setCatalogKeys(cfg)
	catalogs := map[string][]catalog.Entry{
		ck("git@example.com:skills.git", "main"): {
			{Kind: ir.KindSkill, Name: "parent", Resource: requiringSkill("parent", "skill:sibling")},
			{Kind: ir.KindSkill, Name: "sibling", Path: "/cache/skills/sibling"},
		},
		ck("git@example.com:direct.git", "main"): {
			{Kind: ir.KindSkill, Name: "sibling", Path: "/cache/direct/sibling"},
		},
	}

	resolved, errs := Resolve(cfg, catalogs, nil)
	if len(errs) != 0 {
		t.Fatalf("Resolve() errors = %v, want none", errs)
	}
	count := 0
	for _, a := range resolved {
		if a.Name == "sibling" {
			count++
			if a.RegistryURL != "git@example.com:direct.git" {
				t.Fatalf("direct selection must win, got %q", a.RegistryURL)
			}
		}
	}
	if count != 1 {
		t.Fatalf("want exactly one sibling selection, got %d", count)
	}
}

// spec: resource-prerequisites/collection-member-requirement-retains-both-relationships
func TestResolveEnabledExpansionCollectionMemberRequirement(t *testing.T) {
	expand := true
	cfg := &config.Config{Requires: &config.RequiresConfig{Expand: &expand}, Registries: []config.RegistryEntry{
		{URL: "git@example.com:skills.git", Ref: "main", Collections: ks("bundle")},
	}}
	setCatalogKeys(cfg)
	collection := ir.NewCollection("bundle", "1.0.0", "bundle", []ir.CollectionMember{
		{Kind: ir.KindSkill, Name: "member"},
	}, nil, nil, ir.SourceRef{})
	catalogs := requiresCatalogs(
		catalog.Entry{Kind: ir.KindCollection, Name: "bundle", Resource: collection},
		catalog.Entry{Kind: ir.KindSkill, Name: "member", Resource: requiringSkill("member", "skill:helper")},
		catalog.Entry{Kind: ir.KindSkill, Name: "helper"},
	)

	resolved, errs := Resolve(cfg, catalogs, nil)
	if len(errs) != 0 {
		t.Fatalf("Resolve() errors = %v, want none", errs)
	}
	byName := map[string]ResolvedArtifact{}
	for _, a := range resolved {
		byName[a.Name] = a
	}
	member, ok := byName["member"]
	if !ok || member.Via == "" {
		t.Fatalf("collection member must keep collection Via, got %#v", byName)
	}
	helper, ok := byName["helper"]
	if !ok {
		t.Fatalf("implied helper missing from %v", resolvedNames(resolved))
	}
	if helper.Via != "" {
		t.Fatalf("prerequisite provenance must not be collection provenance, Via = %q", helper.Via)
	}
	if len(helper.RequiredBy) != 1 || helper.RequiredBy[0].Name != "member" {
		t.Fatalf("helper RequiredBy = %#v, want [skill member]", helper.RequiredBy)
	}
}

// spec: resource-prerequisites/implied-resources-stay-within-scope-and-effective-targets
func TestResolveEnabledExpansionScopeAndTargets(t *testing.T) {
	expand := true
	cfg := &config.Config{Requires: &config.RequiresConfig{Expand: &expand}, Registries: []config.RegistryEntry{
		{URL: "git@example.com:skills.git", Ref: "main", Skills: ks("parent")},
	}}
	setCatalogKeys(cfg)
	catalogs := requiresCatalogs(
		catalog.Entry{Kind: ir.KindSkill, Name: "parent", Resource: requiringSkill("parent", "skill:sibling")},
		catalog.Entry{Kind: ir.KindSkill, Name: "sibling"},
	)

	resolved, errs := Resolve(cfg, catalogs, nil)
	if len(errs) != 0 {
		t.Fatalf("Resolve() errors = %v, want none", errs)
	}
	var parentSource config.Source
	for _, a := range resolved {
		if a.Name == "parent" {
			parentSource = a.Source
		}
	}
	for _, a := range resolved {
		if a.Name == "sibling" {
			if a.Required {
				t.Fatal("implied resource must not be a required selection")
			}
			if a.Source != parentSource {
				t.Fatalf("implied resource scope = %v, want requiring scope %v", a.Source, parentSource)
			}
		}
	}
}

// spec: resource-prerequisites/cross-scope-exclusion-does-not-change-machine-selection
func TestResolveEnabledExpansionCrossScopeExclusionKeepsMachineSelection(t *testing.T) {
	expand := true
	cfg := &config.Config{Requires: &config.RequiresConfig{Expand: &expand}, Registries: []config.RegistryEntry{
		{URL: "git@example.com:skills.git", Ref: "main", Source: config.RepoCommitted, Skills: kse(nil, []string{"sibling"})},
		{URL: "git@example.com:skills.git", Ref: "main", Source: config.UserPersonal, Skills: ks("parent")},
	}}
	setCatalogKeys(cfg)
	catalogs := requiresCatalogs(
		catalog.Entry{Kind: ir.KindSkill, Name: "parent", Resource: requiringSkill("parent", "skill:sibling")},
		catalog.Entry{Kind: ir.KindSkill, Name: "sibling"},
	)

	resolved, errs := Resolve(cfg, catalogs, nil)
	if len(errs) != 0 {
		t.Fatalf("Resolve() errors = %v, want none; a repo-scope exclusion must not touch machine selection", errs)
	}
	var sibling *ResolvedArtifact
	for i := range resolved {
		if resolved[i].Name == "sibling" {
			sibling = &resolved[i]
		}
	}
	if sibling == nil {
		t.Fatal("machine-scope implied prerequisite missing")
		return
	}
	if sibling.Source != config.UserPersonal {
		t.Fatalf("implied prerequisite scope = %v, want machine scope", sibling.Source)
	}
}

// spec: resource-prerequisites/directory-hints-require-an-absolute-configured-location
func TestResolveEnabledExpansionDirectoryHintRequiresAbsoluteConfiguredLocation(t *testing.T) {
	expand := true
	newCfg := func() *config.Config {
		cfg := &config.Config{Requires: &config.RequiresConfig{Expand: &expand}, Registries: []config.RegistryEntry{
			{URL: "git@example.com:skills.git", Ref: "main", Skills: ks("parent")},
			{URL: "/opt/registry", V4Kind: config.V4SourceDirectory},
		}}
		setCatalogKeys(cfg)
		return cfg
	}
	cfg := newCfg()
	catalogs := map[string][]catalog.Entry{
		ck("git@example.com:skills.git", "main"): {
			{Kind: ir.KindSkill, Name: "parent", Resource: requiringSkill("parent",
				map[string]any{"kind": "skill", "name": "sibling", "registry": "/opt/registry"})},
		},
		cfg.Registries[1].CatalogKey: {
			{Kind: ir.KindSkill, Name: "sibling"},
		},
	}

	resolved, errs := Resolve(cfg, catalogs, nil)
	if len(errs) != 0 {
		t.Fatalf("Resolve() errors = %v, want none", errs)
	}
	if !resolvedNames(resolved)["sibling"] {
		t.Fatal("absolute directory hint must match the configured directory source")
	}

	cfg2 := newCfg()
	catalogs2 := map[string][]catalog.Entry{
		ck("git@example.com:skills.git", "main"): {
			{Kind: ir.KindSkill, Name: "parent", Resource: requiringSkill("parent",
				map[string]any{"kind": "skill", "name": "sibling", "registry": "registry"})},
		},
		cfg2.Registries[1].CatalogKey: {
			{Kind: ir.KindSkill, Name: "sibling"},
		},
	}
	resolved2, errs2 := Resolve(cfg2, catalogs2, nil)
	if resolvedNames(resolved2)["sibling"] {
		t.Fatal("relative directory hint must not match")
	}
	var unmet *UnmetRequirementWarning
	for _, err := range errs2 {
		if errors.As(err, &unmet) {
			break
		}
	}
	if unmet == nil || unmet.Reason != UnmetReasonSourceNotConfigured {
		t.Fatalf("want source-not-configured unmet warning, got %v", errs2)
		return
	}
}

// spec: resource-prerequisites/malformed-candidate-keeps-its-diagnostic-attribution
func TestResolveEnabledExpansionMalformedCandidateRetainsDiagnostic(t *testing.T) {
	cfg := requiresConfig(true, "parent")
	key := cfg.Registries[0].CatalogKey
	catalogs := requiresCatalogs(
		catalog.Entry{Kind: ir.KindSkill, Name: "parent", Resource: requiringSkill("parent", "skill:broken")},
	)
	malformed := malformedFixture(key, skill.MalformedSkill{
		DirName: "broken",
		Path:    "/cache/skills/broken",
		Error:   errors.New("yaml: did not find expected ',' or ']'"),
	})

	resolved, errs := Resolve(cfg, catalogs, nil, WithMalformed(malformed))
	if !resolvedNames(resolved)["parent"] {
		t.Fatalf("requiring resource must remain selected, got %v", resolvedNames(resolved))
	}
	var sme *SelectedMalformedError
	var unmet *UnmetRequirementWarning
	for _, err := range errs {
		if errors.As(err, &sme) {
			continue
		}
		if errors.As(err, &unmet) {
			continue
		}
	}
	if sme == nil || sme.Name != "broken" {
		t.Fatalf("typed malformed diagnostic missing, got %v", errs)
		return
	}
	if unmet == nil || unmet.Reason != UnmetReasonNotFound {
		t.Fatalf("want not-found unmet warning, got %v", errs)
		return
	}
}

// spec: resource-prerequisites/transitive-prerequisites-are-selected-after-collections
func TestResolveEnabledExpansionCrossKindPrerequisite(t *testing.T) {
	expand := true
	cfg := &config.Config{Requires: &config.RequiresConfig{Expand: &expand}, Registries: []config.RegistryEntry{
		{URL: "git@example.com:skills.git", Ref: "main", Skills: ks("parent")},
	}}
	setCatalogKeys(cfg)
	catalogs := requiresCatalogs(
		catalog.Entry{Kind: ir.KindSkill, Name: "parent", Resource: requiringSkill("parent", "command:helper")},
		catalog.Entry{Kind: ir.KindCommand, Name: "helper"},
	)

	resolved, errs := Resolve(cfg, catalogs, nil)
	if len(errs) != 0 {
		t.Fatalf("Resolve() errors = %v, want none", errs)
	}
	for _, a := range resolved {
		if a.Name == "helper" {
			if a.Kind != ir.KindCommand {
				t.Fatalf("cross-kind prerequisite kind = %v, want command", a.Kind)
			}
			return
		}
	}
	t.Fatalf("cross-kind prerequisite missing from %v", resolvedNames(resolved))
}

// spec: resource-prerequisites/excluded-candidate-has-excluded-reason
func TestResolveEnabledExpansionExcludeAllSuppressesCandidate(t *testing.T) {
	expand := true
	cfg := &config.Config{Requires: &config.RequiresConfig{Expand: &expand}, Registries: []config.RegistryEntry{
		{URL: "git@example.com:skills.git", Ref: "main", Skills: ks("parent"), Commands: config.KindSelector{ExcludeAll: true}},
	}}
	setCatalogKeys(cfg)
	catalogs := requiresCatalogs(
		catalog.Entry{Kind: ir.KindSkill, Name: "parent", Resource: requiringSkill("parent", "command:dep")},
		catalog.Entry{Kind: ir.KindCommand, Name: "dep"},
	)

	resolved, errs := Resolve(cfg, catalogs, nil)
	if resolvedNames(resolved)["dep"] {
		t.Fatal("exclude-all must prevent implied admission")
	}
	var unmet *UnmetRequirementWarning
	for _, err := range errs {
		if errors.As(err, &unmet) {
			break
		}
	}
	if unmet == nil || unmet.Reason != UnmetReasonExcluded {
		t.Fatalf("want excluded-reason unmet warning, got %v", errs)
		return
	}
}
