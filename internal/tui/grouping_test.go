package tui

import (
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
)

// groupingTestRows returns a fixture covering several kinds, registry
// identities (including two sources whose display labels collide but whose
// refs differ, and two URL spellings that normalize to the same identity),
// an unknown kind, a local row, and every attention status.
func groupingTestRows() []row {
	return []row{
		mkRow("alpha-skill", withProject, withKind(ir.KindSkill), withRegistry("repo.git", "repo"), withRegistryMeta("main", "frontend")),
		mkRow("beta-command", withProject, withKind(ir.KindCommand), withRegistry("repo.git", "repo"), withRegistryMeta("dev", "frontend")),
		mkRow("gamma-mcp", withGlobal, withKind(ir.KindMcpServer), withRegistry("sec.git", "security")),
		mkRow("delta-skill", withProject, withKind(ir.KindSkill), withRegistry("repo", "other-name")),
		mkRow("epsilon-unknown", withProject, withKind(ir.ResourceKind(99)), withRegistry("sec.git", "security")),
		mkRow("zeta-local", withLocal, withKind(ir.KindSkill)),
		mkRow("pending-one", withProject, withDrift(materialize.DriftMissing), withRegistry("sec.git", "security")),
		mkRow("broken-one", withProject, withDrift(materialize.DriftBroken), withRegistry("repo.git", "repo"), withRegistryMeta("main", "frontend")),
		mkRow("malformed-one", withMalformed("bad yaml"), withRegistry("repo.git", "repo"), withRegistryMeta("main", "frontend")),
		mkRow("required-one", withRequired, withProject, withRegistry("sec.git", "security")),
		mkRow("available-one", withAvailable, withRegistry("repo.git", "repo"), withRegistryMeta("dev", "frontend")),
	}
}

// artifactCount counts how often a resource name appears in the flattened
// tree; grouping must never duplicate or drop a row.
func artifactCount(items []flatItem, name string) int {
	n := 0
	for _, it := range items {
		if it.Kind == flatArtifact && it.Row.Artifact.Name == name {
			n++
		}
	}
	return n
}

// spec: tui-navigation/all-grouping-combinations-retain-distinct-resources
func TestBuildGroupedTreeNormalizedSubpathsMerge(t *testing.T) {
	// Spellings that normalize to one configured subpath share a section.
	rows := []row{
		mkRow("one", withProject, withRegistry("repo.git", "repo"), withRegistryMeta("main", "frontend")),
		mkRow("two", withProject, withRegistry("repo.git", "repo"), withRegistryMeta("main", "./frontend/")),
	}
	items := buildGroupedTree(rows, viewSettings{GroupBy: axisSource, ThenBy: axisNone}, nil)
	var sections int
	for _, it := range items {
		if it.Kind == flatSection {
			sections++
		}
	}
	if sections != 1 {
		t.Fatalf("equivalent normalized subpaths must share one section, got %d", sections)
	}
	if artifactCount(items, "one") != 1 || artifactCount(items, "two") != 1 {
		t.Fatalf("rows lost under normalized subpath merge")
	}
}
