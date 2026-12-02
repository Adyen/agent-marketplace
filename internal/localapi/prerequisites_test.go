package localapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/session"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

type prerequisiteWireEntry struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	State string `json:"state"`
	Hint  string `json:"hint"`
	RowID string `json:"rowId"`
}

type prerequisiteWireRef struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	RowID string `json:"rowId"`
}

type prerequisiteWireRow struct {
	ID                    string                  `json:"id"`
	Name                  string                  `json:"name"`
	Scope                 string                  `json:"scope"`
	Implied               bool                    `json:"implied"`
	HasUnmetPrerequisites bool                    `json:"hasUnmetPrerequisites"`
	Requires              []prerequisiteWireEntry `json:"requires"`
	RequiredBy            []prerequisiteWireRef   `json:"requiredBy"`
}

type prerequisiteWireSnapshot struct {
	Rows []prerequisiteWireRow `json:"rows"`
}

// spec: gui-local-api/snapshot-row-exposes-prerequisite-states-and-target-row-identities
// spec: gui-local-api/snapshot-row-sanitizes-prerequisite-text-and-redacts-hint-credentials
func TestSnapshotPrerequisites(t *testing.T) {
	missingName := "unconfigured\x1b[31m"
	requirements := []any{
		map[string]any{"kind": "skill", "name": "direct"},
		map[string]any{"kind": "skill", "name": "implied"},
		map[string]any{"kind": "skill", "name": "preview"},
		map[string]any{"kind": "skill", "name": "excluded"},
		map[string]any{
			"kind":     "skill",
			"name":     missingName,
			"registry": "https://alice:bad\tsecret@registry.example/repo.git",
			"path":     "https://path-user:path-secret@files.example/skills",
		},
	}
	owner := resolver.ResolvedArtifact{Entry: catalog.Entry{
		Kind: ir.KindSkill,
		Name: "consumer",
		Resource: ir.NewSkill("consumer", "", "", nil, map[string]any{
			"metadata": map[string]any{"requires": requirements},
		}, ir.SourceRef{}),
	}}
	ownerRef := resolver.ResourceRef{Kind: ir.KindSkill, Name: owner.Name}
	direct := resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: ir.KindSkill, Name: "direct"}, RequiredBy: []resolver.ResourceRef{ownerRef}}
	implied := resolver.ResolvedArtifact{
		Entry:      catalog.Entry{Kind: ir.KindSkill, Name: "implied"},
		RequiredBy: []resolver.ResourceRef{ownerRef},
		Implied:    true,
	}
	preview := resolver.ResolvedArtifact{
		Entry:       catalog.Entry{Kind: ir.KindSkill, Name: "preview"},
		RequiredBy:  []resolver.ResourceRef{ownerRef},
		Implied:     true,
		PreviewOnly: true,
	}
	excluded := resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: ir.KindSkill, Name: "excluded"}}
	unconfigured := resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: ir.KindSkill, Name: missingName}}
	collectionMember := resolver.ResolvedArtifact{
		Entry: catalog.Entry{Kind: ir.KindSkill, Name: "collection-member"},
		Via:   "collection:bundle@1.0.0",
	}
	standalone := resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: ir.KindSkill, Name: "standalone"}}

	rows := []session.Row{
		{Artifact: owner, EnabledGlobal: true},
		{Artifact: direct, IsAvailable: true},
		{Artifact: direct, EnabledGlobal: true},
		{Artifact: implied, EnabledGlobal: true},
		{Artifact: preview, IsAvailable: true},
		{Artifact: excluded, IsAvailable: true},
		{Artifact: unconfigured, IsAvailable: true},
		{Artifact: collectionMember, EnabledGlobal: true},
		{Artifact: standalone, EnabledGlobal: true},
	}
	resolved := []resolver.ResolvedArtifact{owner, direct, implied, collectionMember, standalone}
	warnings := []error{
		&resolver.UnmetRequirementWarning{
			ResourceKind: ir.KindSkill, ResourceName: owner.Name,
			Requirement: catalog.Requirement{Kind: ir.KindSkill, Name: "excluded"},
			Reason:      resolver.UnmetReasonExcluded,
		},
		&resolver.UnmetRequirementWarning{
			ResourceKind: ir.KindSkill, ResourceName: owner.Name,
			Requirement: catalog.Requirement{Kind: ir.KindSkill, Name: missingName},
			Reason:      resolver.UnmetReasonSourceNotConfigured,
		},
	}
	session.AnnotatePrerequisiteRows(rows, resolved, []resolver.ResolvedArtifact{preview}, warnings, false)

	present := func() prerequisiteWireSnapshot {
		t.Helper()
		body, err := json.Marshal((&API{}).snapshotPresentationLocked(session.Snapshot{
			Stage: session.SnapshotStageFinal, DriftAssessment: session.DriftReady, Rows: rows,
		}, nil))
		if err != nil {
			t.Fatal(err)
		}
		var got prerequisiteWireSnapshot
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	find := func(got prerequisiteWireSnapshot, name, scope string) prerequisiteWireRow {
		t.Helper()
		for _, row := range got.Rows {
			if row.Name == name && (scope == "" || row.Scope == scope) {
				return row
			}
		}
		t.Fatalf("snapshot lacks %s row %q", scope, name)
		return prerequisiteWireRow{}
	}
	assertRelationships := func(got prerequisiteWireSnapshot) {
		t.Helper()
		consumer := find(got, "consumer", "user")
		states := make([]string, len(consumer.Requires))
		for i, entry := range consumer.Requires {
			states[i] = entry.State
		}
		if strings.Join(states, ",") != "met,implied,preview,excluded,unmet" {
			t.Fatalf("requires states = %v, want declaration order met, implied, preview, excluded, unmet", states)
		}
		if !consumer.HasUnmetPrerequisites {
			t.Fatal("consumer lacks unmet-prerequisite flag")
		}
		if consumer.Requires[0].RowID != find(got, "direct", "user").ID {
			t.Fatalf("met prerequisite rowId = %q, want resolved row %q", consumer.Requires[0].RowID, find(got, "direct", "user").ID)
		}
		if consumer.Requires[1].RowID != find(got, "implied", "user").ID {
			t.Fatalf("implied prerequisite rowId = %q, want %q", consumer.Requires[1].RowID, find(got, "implied", "user").ID)
		}
		if consumer.Requires[2].RowID != find(got, "preview", "available").ID {
			t.Fatalf("preview prerequisite rowId = %q, want %q", consumer.Requires[2].RowID, find(got, "preview", "available").ID)
		}
		if consumer.Requires[3].RowID != find(got, "excluded", "available").ID {
			t.Fatalf("excluded prerequisite rowId = %q, want %q", consumer.Requires[3].RowID, find(got, "excluded", "available").ID)
		}
		if consumer.Requires[4].RowID != "" {
			t.Fatalf("source-not-configured prerequisite rowId = %q, want none despite matching available row", consumer.Requires[4].RowID)
		}
		if consumer.Requires[4].Name != "unconfigured\\x1B[31m" {
			t.Fatalf("unconfigured name = %q, want sanitized text", consumer.Requires[4].Name)
		}
		hint := consumer.Requires[4].Hint
		if strings.Contains(hint, "alice") || strings.Contains(hint, "bad") || strings.Contains(hint, "secret") ||
			strings.Contains(hint, "\t") || !strings.Contains(hint, "[redacted URL]") ||
			!strings.Contains(hint, "https://***@files.example/skills") {
			t.Fatalf("provider hint = %q, want malformed URL credentials removed and valid URL host/path retained", hint)
		}
		impliedRow := find(got, "implied", "user")
		if !impliedRow.Implied || len(impliedRow.RequiredBy) != 1 {
			t.Fatalf("implied row = %+v, want implied with one prerequisite dependent", impliedRow)
		}
		if impliedRow.RequiredBy[0].RowID != consumer.ID {
			t.Fatalf("requiredBy rowId = %q, want consumer row %q", impliedRow.RequiredBy[0].RowID, consumer.ID)
		}
		previewRow := find(got, "preview", "available")
		if previewRow.Implied {
			t.Fatal("preview-only row is marked implied")
		}
		if len(find(got, "collection-member", "user").RequiredBy) != 0 {
			t.Fatal("collection membership appeared in requiredBy")
		}
		empty := find(got, "standalone", "user")
		if empty.Requires == nil || empty.RequiredBy == nil {
			t.Fatalf("unrelated row arrays = requires:%#v requiredBy:%#v, want non-null empty arrays", empty.Requires, empty.RequiredBy)
		}
	}

	snapshot := present()
	assertRelationships(snapshot)

	api := &API{
		current:           &snapshotDTO{Rows: []rowDTO{}},
		snapshotRowsKnown: true,
		authoritativeRows: rows,
	}
	api.publishDiscoveryLocked()
	body, err := json.Marshal(api.current)
	if err != nil {
		t.Fatal(err)
	}
	var afterDiscovery prerequisiteWireSnapshot
	if err := json.Unmarshal(body, &afterDiscovery); err != nil {
		t.Fatal(err)
	}
	assertRelationships(afterDiscovery)
}
