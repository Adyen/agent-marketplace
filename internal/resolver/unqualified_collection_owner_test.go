package resolver

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
)

// spec: resource-selection/nested-organization-member-retains-harness-diagnostics
func TestResolveUnqualifiedNestedMemberKeepsIncompatibleOrganizationPolicy(t *testing.T) {
	for _, required := range []bool{false, true} {
		t.Run(map[bool]string{false: "default warning", true: "required error"}[required], func(t *testing.T) {
			cfg := &config.Config{Registries: []config.RegistryEntry{
				{URL: monorepoURL, Ref: "main", Source: config.Organization, Required: required, Default: !required, Skills: ks("direct"), Harnesses: []string{"factory"}},
				{URL: collectionsHost, Ref: "main", Source: config.RepoCommitted, Collections: ks("outer"), Harnesses: []string{"claude"}},
			}}
			setCatalogKeys(cfg)
			nested := ir.NewCollection("nested", "", "", []ir.CollectionMember{{Name: "member", Kind: ir.KindSkill}}, nil, nil, ir.SourceRef{})
			outer := ir.NewCollection("outer", "", "", nil, []string{"nested"}, nil, ir.SourceRef{})
			catalogs := map[string][]catalog.Entry{
				cfg.Registries[0].CatalogKey: {
					{Kind: ir.KindCollection, Name: "nested", Resource: nested},
					{Kind: ir.KindSkill, Name: "direct"},
					{Kind: ir.KindSkill, Name: "member"},
				},
				cfg.Registries[1].CatalogKey: {{Kind: ir.KindCollection, Name: "outer", Resource: outer}},
			}
			resolved, errs := Resolve(cfg, catalogs, nil, WithTargetHarnesses([]hcc.Target{hcc.TargetClaude, hcc.TargetFactory}))
			if len(resolved) != 1 || resolved[0].Name != "direct" || len(errs) != 1 {
				t.Fatalf("Resolve = %#v, %v; want direct resource and incompatible nested member diagnostic", resolved, errs)
			}
			if required {
				var incompatible *IncompatibleOrganizationRequirement
				if !errors.As(errs[0], &incompatible) || incompatible.Kind != ir.KindSkill || incompatible.Name != "member" || IsWarning(errs[0]) {
					t.Fatalf("nested required member lost hard organization diagnostic: %v", errs)
				}
			} else {
				var incompatible *IncompatibleOrganizationDefault
				if !errors.As(errs[0], &incompatible) || incompatible.Kind != ir.KindSkill || incompatible.Name != "member" || !IsWarning(errs[0]) {
					t.Fatalf("nested default member lost organization warning: %v", errs)
				}
			}
		})
	}
}
