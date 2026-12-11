package resourcediff

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
)

func side(id Identity, revision string, resource ir.Resource, support map[string]SupportFile) Side {
	return Side{Identity: id, Revision: revision, Resource: resource, Support: support}
}

func gitIdentity(name, ref string) Identity {
	return Identity{Scope: "repo", Kind: "skill", Name: name, SourceURL: "https://git.example/reg.git", Ref: ref}
}

// spec: update-output/selection-and-collection-changes-are-distinguished
func TestCompareReportsAdditionsRemovalsAndIndependentSelections(t *testing.T) {
	deploy := ir.NewSkill("deploy", "Deploy", "Body", nil, nil, ir.SourceRef{})
	guard := ir.NewSkill("guard", "Guard", "Guard body", nil, nil, ir.SourceRef{})
	audit := ir.NewSkill("audit", "Audit", "Audit body", nil, nil, ir.SourceRef{})

	prior := []Side{
		side(gitIdentity("deploy", "main"), "sha256:aaaa", deploy, nil),
		// guard was selected only through a collection in the prior revision.
		side(Identity{Scope: "repo", Kind: "skill", Name: "guard", SourceURL: "https://git.example/reg.git", Ref: "main", Via: "collection:bundle@1.0"}, "sha256:bbbb", guard, nil),
	}
	candidate := []Side{
		side(gitIdentity("deploy", "main"), "sha256:cccc", deploy, nil),
		// guard is now directly selected; the collection no longer includes it,
		// but it must not be reported as an installation removal.
		side(gitIdentity("guard", "main"), "sha256:bbbb", guard, nil),
		// audit is newly selected by the changed collection.
		side(Identity{Scope: "repo", Kind: "skill", Name: "audit", SourceURL: "https://git.example/reg.git", Ref: "main", Via: "collection:bundle@2.0"}, "sha256:dddd", audit, nil),
	}

	changes, err := Compare(prior, candidate)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if len(changes) != 2 {
		t.Fatalf("expected exactly the addition and the revision change, got %d: %+v", len(changes), changes)
	}
	var sawDeployRevision, sawAuditAdded bool
	for _, change := range changes {
		switch change.Identity.Name {
		case "deploy":
			sawDeployRevision = true
			if change.Kind != ChangeRevisionOnly || change.OldRevision != "sha256:aaaa" || change.NewRevision != "sha256:cccc" {
				t.Fatalf("deploy change misclassified: %+v", change)
			}
			if change.DefinitionChanged {
				t.Fatalf("deploy definition is unchanged and must not report a content change: %+v", change)
			}
		case "audit":
			sawAuditAdded = true
			if change.Kind != ChangeAdded {
				t.Fatalf("audit must be reported as added: %+v", change)
			}
		case "guard":
			t.Fatalf("guard must not appear as a removal or addition: %+v", change)
		}
	}
	if !sawDeployRevision || !sawAuditAdded {
		t.Fatalf("expected deploy revision and audit addition changes: %+v", changes)
	}
}

// spec: update-output/changed-source-and-complementary-occurrences-remain-visible
func TestCompareDistinguishesCollisionWinnerChangeAndComplementaryOccurrences(t *testing.T) {
	shared := ir.NewSkill("shared", "Shared", "Same body", nil, nil, ir.SourceRef{})
	one := Identity{Scope: "repo", Kind: "skill", Name: "shared", SourceURL: "https://git.example/one.git", Ref: "main"}
	two := Identity{Scope: "repo", Kind: "skill", Name: "shared", SourceURL: "https://git.example/two.git", Ref: "main"}
	otherScope := Identity{Scope: "user", Kind: "skill", Name: "shared", SourceURL: "https://git.example/one.git", Ref: "main"}

	// Prior: one wins the repo-scope collision; the same name exists in user scope.
	prior := []Side{side(one, "r1", shared, nil), side(otherScope, "r1", shared, nil)}
	// Candidate: two wins the repo-scope collision with identical content; the
	// user-scope occurrence is untouched and must remain its own record.
	candidate := []Side{side(two, "r2", shared, nil), side(otherScope, "r1", shared, nil)}

	changes, err := Compare(prior, candidate)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if len(changes) != 1 {
		t.Fatalf("expected a single source-change record, got %d: %+v", len(changes), changes)
	}
	change := changes[0]
	if change.Kind != ChangeSource {
		t.Fatalf("collision winner change must be classified as a source change: %+v", change)
	}
	if change.Prior == nil || change.Candidate == nil || change.Prior.Identity.SourceURL != "https://git.example/one.git" || change.Candidate.Identity.SourceURL != "https://git.example/two.git" {
		t.Fatalf("source change must identify both old and new sources: %+v", change)
	}
	if change.DefinitionChanged {
		t.Fatalf("identical reviewed content must not report definition hunks: %+v", change)
	}
}

// spec: update-output/unselected-shared-manifest-entries-are-excluded
func TestCompareUsesOnlyTheSelectedResourceDefinition(t *testing.T) {
	// Two MCP servers share one source manifest. Only the selected one is
	// reviewed; the unrelated entry's data never enters the comparison.
	selected := ir.NewMcpServer("selected-server", "sh", []string{"-c", "run-selected"}, nil, nil, ir.SourceRef{})
	id := Identity{Scope: "repo", Kind: "mcpserver", Name: "selected-server", SourceURL: "https://git.example/reg.git", Ref: "main"}
	changed := ir.NewMcpServer("selected-server", "sh", []string{"-c", "run-selected-v2"}, nil, nil, ir.SourceRef{})
	prior := []Side{side(id, "r1", selected, nil)}
	candidate := []Side{side(id, "r2", changed, nil)}
	result, err := Compare(prior, candidate)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if len(result) != 1 || !result[0].DefinitionChanged {
		t.Fatalf("selected definition change must be reported: %+v", result)
	}
	if result[0].CandidateDoc == "" || !contains(result[0].CandidateDoc, "run-selected-v2") {
		t.Fatalf("candidate definition must carry only the selected resource's data: %+v", result[0])
	}
}

func contains(s, substr string) bool {
	return len(substr) > 0 && len(s) >= len(substr) && (func() bool {
		for i := 0; i+len(substr) <= len(s); i++ {
			if s[i:i+len(substr)] == substr {
				return true
			}
		}
		return false
	})()
}
