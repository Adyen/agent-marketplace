package analyze

import (
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

func TestPluginFindingBudgetFollowsFileOrder(t *testing.T) {
	opts := Options{Policy: PublicPolicy(), Limits: Limits{MaxFindings: 1}}
	note := []byte("<!-- note -->")
	for want, files := range map[string]FileSet{
		"a.md": {"z.md": note, "y.md": note, "a.md": note},
		"a.sh": {"z.sh": nil, "y.sh": nil, "a.sh": nil},
	} {
		report, err := NewEngine().AnalyzePlugin(t.Context(), &ir.Plugin{}, files, opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Findings) != 1 || report.Findings[0].SourceRange == nil || report.Findings[0].SourceRange.File != want {
			t.Errorf("expected the warning for %s, got %+v", want, report.Findings)
		}
	}
}

// spec: marketplace-analysis/dense-comment-findings-retain-ordered-rune-locations
func TestDenseCommentFindingsRetainOrderedRuneLocations(t *testing.T) {
	const count = 64
	findings := ScanHTMLComments(strings.Repeat("é<!-- inert note -->\n", count), "inert.md", "fixture")
	if len(findings) != count {
		t.Fatalf("finding count = %d, want %d", len(findings), count)
	}
	for index, finding := range findings {
		if finding.Code != FindingHTMLComment || finding.Analyzer != "fixture" || finding.SourceRange == nil || finding.SourceRange.File != "inert.md" || finding.SourceRange.Line != index+1 || finding.SourceRange.Column != 2 {
			t.Fatalf("finding %d changed identity/order/location: %+v", index, finding)
		}
	}
}
