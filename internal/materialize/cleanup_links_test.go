package materialize

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
)

func cleanupLinkSkill(t *testing.T, name string, machine bool, targets ...hcc.Target) resolver.ResolvedArtifact {
	resource := devinResolved(t, name, ir.NewSkill(name, "skill", name+" original", nil, nil, ir.SourceRef{}), machine)
	resource.Kind = ir.KindSkill
	resource.Harnesses = targets
	resource.RegistryURL = "https://example.invalid/registry.git"
	resource.Ref = "main"
	resource.CatalogKey = "locked-catalog"
	return resource
}

func seedCleanupLinks(t *testing.T, repo string, resources ...resolver.ResolvedArtifact) {
	t.Helper()
	report, err := Run(context.Background(), repo, resources)
	if err != nil || report == nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("seed=%#v error=%v", report, err)
	}
}
