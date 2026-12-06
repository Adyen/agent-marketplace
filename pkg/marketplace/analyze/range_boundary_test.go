package analyze

import (
	"strings"
	"testing"
)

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
