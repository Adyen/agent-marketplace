package pipeline

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/skill"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
)

func issueMessages(issues []InspectionIssue) []string {
	msgs := make([]string, 0, len(issues))
	for _, issue := range issues {
		msgs = append(msgs, issue.Err.Error())
	}
	return msgs
}

// spec: inspection-outcomes/warning-only-inspection
func TestInspectionWarningOnlyRemainsSuccessful(t *testing.T) {
	resolved := ResolveResult{
		Warnings: []error{errors.New("config warning")},
		CatalogErrors: []error{
			&catalog.OverlappingEntryWarning{Dir: "reg", SecondURL: "https://example.com/reg.git", SecondPath: "sub"},
		},
		ResolveErrors: []error{
			&resolver.SelectedNotFoundError{Kind: ir.KindSkill, Name: "missing-skill", URL: "https://example.com/reg.git"},
		},
		CatalogLoad: catalog.LoadResult{Malformed: []skill.MalformedSkill{
			{DirName: "broken", Path: "skills/broken", Error: errors.New("bad frontmatter")},
		}},
	}
	report := &materialize.Report{Diags: []diag.Diagnostic{
		{Code: "compile.warn", Severity: diag.SeverityWarning, Resource: "alpha", Message: "lossy"},
	}}

	inspection := buildInspection(resolved, report, nil)
	if !inspection.Healthy() {
		t.Fatalf("warning-only inspection must stay healthy; issues: %v", issueMessages(inspection.Issues))
	}
	if len(inspection.Issues) == 0 {
		t.Fatal("healthy inspection must still preserve its warnings")
	}
}
