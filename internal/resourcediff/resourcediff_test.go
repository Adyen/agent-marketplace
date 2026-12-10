package resourcediff

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"strings"
	"testing"
)

// spec: update-output/equivalent-git-and-marketplace-definitions-use-the-same-review-view
func TestEquivalentResourcesRenderIdenticalReviewViews(t *testing.T) {
	// Two resources that carry the same semantics but were produced through
	// different ingestion paths: one built with a different description
	// formatting/source location and Extra key ordering.
	gitSide := ir.NewSkillWithOptions("deploy", "Deploy it", "Body text.", []string{"user"}, map[string]any{"b-extra": "two", "a-extra": "one"}, ir.SourceRef{File: "skills/deploy/SKILL.md", Line: 3})
	marketplaceSide := ir.NewSkillWithOptions("deploy", "Deploy it", "Body text.", []string{"user"}, map[string]any{"a-extra": "one", "b-extra": "two"}, ir.SourceRef{File: "payload/skill.json"})
	_, gitDoc, err := Definition(gitSide)
	if err != nil {
		t.Fatalf("Definition: %v", err)
	}
	_, mpDoc, err := Definition(marketplaceSide)
	if err != nil {
		t.Fatalf("Definition: %v", err)
	}
	if gitDoc != mpDoc {
		t.Fatalf("equivalent resources must render identical review views:\ngit:\n%s\nmarketplace:\n%s", gitDoc, mpDoc)
	}
	// Source locations must not leak into the review view.
	if strings.Contains(gitDoc, "SKILL.md") || strings.Contains(gitDoc, "payload") {
		t.Fatalf("source location leaked into normalized definition:\n%s", gitDoc)
	}
}

// spec: update-output/authored-values-are-shown-without-resolving-local-secrets
func TestDefinitionShowsAuthoredLiteralReferencesWithoutEnvExpansion(t *testing.T) {
	t.Setenv("AM_DIFF_TEST_SECRET", "local-machine-secret-value")
	server := ir.NewMcpServerWithOptions("runner", "sh", []string{"-c", "printenv AUTHORED_TOKEN"}, map[string]string{"AUTHORED_TOKEN": "${AM_DIFF_TEST_SECRET}"}, nil, ir.SourceRef{})
	_, doc, err := Definition(server)
	if err != nil {
		t.Fatalf("Definition: %v", err)
	}
	if !strings.Contains(doc, `${AM_DIFF_TEST_SECRET}`) {
		t.Fatalf("authored environment reference must be shown literally:\n%s", doc)
	}
	if strings.Contains(doc, "local-machine-secret-value") {
		t.Fatalf("local environment value must never be expanded into review content:\n%s", doc)
	}
}
