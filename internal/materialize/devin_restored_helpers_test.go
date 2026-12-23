package materialize

import (
	"bufio"
	"context"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/harness"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
)

func devinMcpDesired(t *testing.T, key, command string) ownedJSONEntry {
	t.Helper()
	raw, err := canonicalOwnedJSON([]byte(`{"command":"` + command + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	return ownedJSONEntry{
		rel:       harness.DevinMcpConfigFile,
		kind:      ownership.KindMcpServer,
		container: "mcpServers",
		key:       key,
		raw:       raw,
		identity:  ownership.McpIdentityDigest(key),
		resource:  "resource-" + key,
	}
}

func newDevinReport() *Report {
	return &Report{PerTarget: make(map[hcc.Target]TargetReport)}
}

func scanFor(scanner *bufio.Scanner, token string) bool {
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), token) {
			return true
		}
	}
	return false
}

func reconcileDevinAggregates(ctx context.Context, report *Report, key outputKey, outDir string, work *ownedJSONAggregateWork, dryRun bool) *Report {
	registry, err := harness.NewInstallationAdapterRegistry()
	if err != nil {
		report.Diags = append(report.Diags, ownedAggregateDiag(diag.CodeMaterializeDevinAggregateWrite, key, "", err.Error()))
		return report
	}
	adapter, ok := registry.LookupAdapter(hcc.TargetDevin)
	if !ok {
		report.Diags = append(report.Diags, ownedAggregateDiag(diag.CodeMaterializeDevinAggregateWrite, key, "", "Devin installation adapter is not registered"))
		return report
	}
	destination := harness.Destination{ID: "default", Root: outDir, Info: adapter.Info(), InstallationEvidence: true}
	return (devinOwnedAggregateHandler{}).reconcile(ctx, report, ownedAggregateState{values: map[outputKey]any{key: work}}, ownedAggregateState{}, key, outDir, []harness.Destination{destination}, dryRun)
}
